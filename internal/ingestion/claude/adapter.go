package claude

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/domain"
	"github.com/ZhaoJun233/sidexis/internal/ingestion"
)

const (
	defaultRecentWindow      = 24 * time.Hour
	defaultMaxRecentProjects = 10
)

// Options 配置 Claude Code 真实日志适配器
type Options struct {
	RootDir           string
	SourceName        string
	PollInterval      time.Duration
	RecentWindow      time.Duration
	MaxRecentProjects int
}

// Adapter 负责只读发现并实时增量消费本机 Claude Code 会话与子 Agent 日志
type Adapter struct {
	opts Options
}

// NewAdapter 创建 Claude Code 日志适配器
func NewAdapter(opts Options) *Adapter {
	if strings.TrimSpace(opts.SourceName) == "" {
		opts.SourceName = "claude"
	}
	if opts.PollInterval <= 0 {
		opts.PollInterval = ingestion.DefaultPollInterval
	}
	if opts.RecentWindow <= 0 {
		opts.RecentWindow = defaultRecentWindow
	}
	if opts.MaxRecentProjects <= 0 {
		opts.MaxRecentProjects = defaultMaxRecentProjects
	}
	return &Adapter{opts: opts}
}

// Name 返回适配器唯一标识
func (a *Adapter) Name() string {
	return a.opts.SourceName
}

// Start 启动符号链接感知监听、冷归档排除与增量日志消费循环
func (a *Adapter) Start(ctx context.Context, out chan<- domain.SessionEvent) error {
	tailPool := ingestion.NewTailPool()
	correlators := make(map[string]*RequestCorrelator)
	activeSessions := make(map[string]struct{})
	trackedTranscripts := make(map[string]struct{})
	seenSubMeta := make(map[string]int64)
	seenSessionIdx := make(map[string]int64)

	realRoot, _ := ingestion.ResolveRealPath(a.opts.RootDir)

	// 启动扫描：加载活跃 sessions/<pid>.json 与最近 24h 前 10 个活跃项目会话，严格跳过 transcripts/
	// 首次监听会再次枚举文件，保留未准入主日志在发现时的指纹以识别交接期写入。
	baseline := make(map[string]ingestion.WatchEvent)
	if realRoot != "" {
		a.initialDiscovery(ctx, realRoot, out, tailPool, correlators, activeSessions, trackedTranscripts, seenSessionIdx, seenSubMeta, baseline)
	}

	watchCh := make(chan ingestion.WatchEvent, 128)
	watcher := ingestion.NewWatcher(ingestion.WatcherOptions{
		RootDir:      a.opts.RootDir,
		PollInterval: a.opts.PollInterval,
		SkipDir:      shouldSkipClaudeDir,
		MatchFile:    shouldMatchClaudeFile,
	})

	watchErrCh := make(chan error, 1)
	go func() {
		watchErrCh <- watcher.Run(ctx, watchCh)
	}()

	for {
		select {
		case <-ctx.Done():
			<-watchErrCh
			return nil

		case err := <-watchErrCh:
			return err

		case ev := <-watchCh:
			if !ev.Initial {
				baseline = nil
			}
			curRoot, _ := ingestion.ResolveRealPath(a.opts.RootDir)
			if curRoot == "" {
				continue
			}
			rel, relErr := filepath.Rel(curRoot, ev.Path)
			if relErr != nil || strings.HasPrefix(rel, "..") {
				continue
			}
			relSlash := filepath.ToSlash(rel)

			switch {
			case isSessionIndexRel(relSlash):
				a.handleSessionIndexFile(ctx, curRoot, ev.Path, ev.ModTime, out, tailPool, correlators, activeSessions, trackedTranscripts, seenSessionIdx, seenSubMeta)

			case isMainTranscriptRel(relSlash):
				sessionID := sessionIDFromTranscriptPath(ev.Path)
				_, isTracked := trackedTranscripts[ev.Path]
				_, isActive := activeSessions[sessionID]
				before, known := baseline[ev.Path]
				delete(baseline, ev.Path)
				unchanged := ev.Initial && known && ev.Size == before.Size && ev.ModTime.Equal(before.ModTime)
				if !isTracked && !isActive && (unchanged || time.Since(ev.ModTime) > a.opts.RecentWindow) {
					continue
				}
				trackedTranscripts[ev.Path] = struct{}{}
				a.consumeTranscriptFile(ctx, ev.Path, sessionID, "", ev.ModTime, tailPool, correlators, out)
				if !isTracked {
					a.consumeSessionSubagents(ctx, ev.Path, sessionID, tailPool, correlators, seenSubMeta, out)
				}

			case isSubagentMetaRel(relSlash):
				sessionID, subID := parseSubagentRelIDs(relSlash)
				parent := filepath.Dir(filepath.Dir(ev.Path)) + ".jsonl"
				if _, admitted := trackedTranscripts[parent]; !admitted || !ingestion.WithinRoot(curRoot, parent, false) || sessionID == "" || subID == "" {
					continue
				}
				if prev, ok := seenSubMeta[ev.Path]; ok && prev == ev.ModTime.UnixNano() {
					continue
				}
				seenSubMeta[ev.Path] = ev.ModTime.UnixNano()
				if data, err := ingestion.ReadLog(a.opts.RootDir, ev.Path); err == nil {
					if parsed, parseErr := ParseSubagentMeta(data, sessionID, subID, ev.ModTime); parseErr == nil && parsed != nil {
						a.emit(ctx, out, *parsed)
					}
				}

			case isSubagentTranscriptRel(relSlash):
				sessionID, subID := parseSubagentRelIDs(relSlash)
				parent := filepath.Dir(filepath.Dir(ev.Path)) + ".jsonl"
				if _, admitted := trackedTranscripts[parent]; !admitted || !ingestion.WithinRoot(curRoot, parent, false) || sessionID == "" || subID == "" {
					continue
				}
				a.consumeTranscriptFile(ctx, ev.Path, sessionID, subID, ev.ModTime, tailPool, correlators, out)
			}
		}
	}
}

func (a *Adapter) initialDiscovery(
	ctx context.Context,
	realRoot string,
	out chan<- domain.SessionEvent,
	tailPool *ingestion.TailPool,
	correlators map[string]*RequestCorrelator,
	activeSessions map[string]struct{},
	trackedTranscripts map[string]struct{},
	seenSessionIdx map[string]int64,
	seenSubMeta map[string]int64,
	baseline map[string]ingestion.WatchEvent,
) {
	// 第一步：读取 sessions/<pid>.json 活跃会话索引
	sessionsDir := filepath.Join(realRoot, "sessions")
	if entries, err := readDirInRoot(realRoot, sessionsDir); err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".json") {
				continue
			}
			fp := filepath.Join(sessionsDir, e.Name())
			info, infoErr := e.Info()
			if infoErr != nil {
				continue
			}
			seenSessionIdx[fp] = info.ModTime().UnixNano()
			data, readErr := ingestion.ReadLog(a.opts.RootDir, fp)
			if readErr != nil {
				continue
			}
			if ev, parseErr := ParseSessionIndex(data, fp); parseErr == nil && ev != nil && validSessionSegment(ev.SessionID) {
				activeSessions[ev.SessionID] = struct{}{}
				a.emit(ctx, out, *ev)
			}
		}
	}

	// 第二步：扫描 projects/ 下的主转录文件，严格排除冷归档 transcripts/
	projectsDir := filepath.Join(realRoot, "projects")
	type transcriptCandidate struct {
		path      string
		sessionID string
		modTime   time.Time
		size      int64
		isActive  bool
	}
	var candidates []transcriptCandidate

	_ = filepath.WalkDir(projectsDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if d.IsDir() {
			if strings.EqualFold(d.Name(), "subagents") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(strings.ToLower(d.Name()), ".jsonl") {
			return nil
		}
		rel, relErr := filepath.Rel(realRoot, path)
		if relErr != nil || !isMainTranscriptRel(filepath.ToSlash(rel)) || !ingestion.WithinRoot(realRoot, path, false) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		sid := sessionIDFromTranscriptPath(path)
		_, isAct := activeSessions[sid]
		if !isAct && time.Since(info.ModTime()) > a.opts.RecentWindow {
			return nil
		}
		candidates = append(candidates, transcriptCandidate{
			path:      path,
			sessionID: sid,
			modTime:   info.ModTime(),
			size:      info.Size(),
			isActive:  isAct,
		})
		return nil
	})

	// 按修改时间倒序排列：全部活跃会话 + 最近 24 小时修改的前 N 个非活跃项目
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].modTime.Equal(candidates[j].modTime) {
			return candidates[i].path < candidates[j].path
		}
		return candidates[i].modTime.After(candidates[j].modTime)
	})

	projects := map[string]bool{}
	for _, c := range candidates {
		if !c.isActive {
			project := filepath.Dir(c.path)
			if !projects[project] && len(projects) >= a.opts.MaxRecentProjects {
				baseline[c.path] = ingestion.WatchEvent{ModTime: c.modTime, Size: c.size}
				continue
			}
			projects[project] = true
		}
		trackedTranscripts[c.path] = struct{}{}
		a.consumeTranscriptFile(ctx, c.path, c.sessionID, "", c.modTime, tailPool, correlators, out)
		a.consumeSessionSubagents(ctx, c.path, c.sessionID, tailPool, correlators, seenSubMeta, out)
	}
}

func (a *Adapter) handleSessionIndexFile(
	ctx context.Context,
	realRoot string,
	path string,
	modTime time.Time,
	out chan<- domain.SessionEvent,
	tailPool *ingestion.TailPool,
	correlators map[string]*RequestCorrelator,
	activeSessions map[string]struct{},
	trackedTranscripts map[string]struct{},
	seenSessionIdx map[string]int64,
	seenSubMeta map[string]int64,
) {
	if prev, ok := seenSessionIdx[path]; ok && prev == modTime.UnixNano() {
		return
	}
	seenSessionIdx[path] = modTime.UnixNano()
	data, err := ingestion.ReadLog(a.opts.RootDir, path)
	if err != nil {
		return
	}
	ev, parseErr := ParseSessionIndex(data, path)
	if parseErr != nil || ev == nil || !validSessionSegment(ev.SessionID) {
		return
	}
	activeSessions[ev.SessionID] = struct{}{}
	a.emit(ctx, out, *ev)

	// 若该活跃会话对应的主转录已存在但尚未追踪，立即加载
	projectsDir := filepath.Join(realRoot, "projects")
	if entries, err := readDirInRoot(realRoot, projectsDir); err == nil {
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			candidate := filepath.Join(projectsDir, e.Name(), ev.SessionID+".jsonl")
			if fi, statErr := os.Stat(candidate); statErr == nil && ingestion.WithinRoot(realRoot, candidate, false) {
				if _, tracked := trackedTranscripts[candidate]; !tracked {
					trackedTranscripts[candidate] = struct{}{}
					a.consumeTranscriptFile(ctx, candidate, ev.SessionID, "", fi.ModTime(), tailPool, correlators, out)
					a.consumeSessionSubagents(ctx, candidate, ev.SessionID, tailPool, correlators, seenSubMeta, out)
				}
				break
			}
		}
	}
}

func (a *Adapter) consumeSessionSubagents(
	ctx context.Context,
	mainTranscriptPath string,
	sessionID string,
	tailPool *ingestion.TailPool,
	correlators map[string]*RequestCorrelator,
	seenSubMeta map[string]int64,
	out chan<- domain.SessionEvent,
) {
	subDir := filepath.Join(strings.TrimSuffix(mainTranscriptPath, filepath.Ext(mainTranscriptPath)), "subagents")
	entries, err := readDirInRoot(a.opts.RootDir, subDir)
	if err != nil {
		return
	}
	// 先加载 .meta.json，再消费 .jsonl，确保元信息先于工具动作到达 Hub
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".meta.json") {
			continue
		}
		fp := filepath.Join(subDir, e.Name())
		fi, infoErr := e.Info()
		if infoErr != nil {
			continue
		}
		subID := extractAgentIDFromFilename(e.Name())
		if subID == "" {
			continue
		}
		seenSubMeta[fp] = fi.ModTime().UnixNano()
		if data, readErr := ingestion.ReadLog(a.opts.RootDir, fp); readErr == nil {
			if ev, parseErr := ParseSubagentMeta(data, sessionID, subID, fi.ModTime()); parseErr == nil && ev != nil && validSessionSegment(ev.SessionID) {
				a.emit(ctx, out, *ev)
			}
		}
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		fp := filepath.Join(subDir, e.Name())
		fi, infoErr := e.Info()
		if infoErr != nil {
			continue
		}
		subID := extractAgentIDFromFilename(e.Name())
		if subID == "" {
			continue
		}
		a.consumeTranscriptFile(ctx, fp, sessionID, subID, fi.ModTime(), tailPool, correlators, out)
	}
}

func (a *Adapter) consumeTranscriptFile(
	ctx context.Context,
	path string,
	sessionID string,
	subagentID string,
	modTime time.Time,
	tailPool *ingestion.TailPool,
	correlators map[string]*RequestCorrelator,
	out chan<- domain.SessionEvent,
) {
	lines, rotated, err := tailPool.ReadBatch(a.opts.RootDir, path)
	if rotated {
		delete(correlators, path)
	}
	if err != nil || len(lines) == 0 {
		return
	}
	corr := correlators[path]
	if corr == nil {
		corr = NewRequestCorrelator()
		correlators[path] = corr
	}
	// 首次消费主转录前先兜底注册一次会话日志路径，确保资源管理器定位可用（不覆盖显式会话名）
	if subagentID == "" {
		projectLabel := filepath.Base(filepath.Dir(path))
		a.emit(ctx, out, domain.SessionEvent{
			ID:        "init-" + sessionID,
			Source:    "claude",
			SessionID: sessionID,
			Type:      domain.EventSessionMeta,
			Timestamp: modTime,
			Meta: &domain.SessionMetaPayload{
				ProjectName: projectLabel,
				LogPath:     path,
			},
		})
	}

	lctx := LineContext{
		SessionID:    sessionID,
		SubagentID:   subagentID,
		LogPath:      path,
		FallbackTime: modTime,
	}
	for _, line := range lines {
		parsed := ParseTranscriptLineWithCorrelator(line, lctx, corr)
		for _, ev := range parsed {
			a.emit(ctx, out, ev)
		}
	}
}

// shouldSkipClaudeDir 仅保留 sessions/ 与 projects/ 子树，明确跳过 transcripts/ 等冷归档目录
func shouldSkipClaudeDir(relSlash string) bool {
	if relSlash == "" || relSlash == "." {
		return false
	}
	parts := strings.Split(relSlash, "/")
	top := strings.ToLower(parts[0])
	if top == "transcripts" {
		return true
	}
	return top != "sessions" && top != "projects"
}

func shouldMatchClaudeFile(relSlash string) bool {
	return isSessionIndexRel(relSlash) ||
		isMainTranscriptRel(relSlash) ||
		isSubagentMetaRel(relSlash) ||
		isSubagentTranscriptRel(relSlash)
}

func isSessionIndexRel(relSlash string) bool {
	parts := strings.Split(relSlash, "/")
	return len(parts) == 2 && strings.EqualFold(parts[0], "sessions") && strings.HasSuffix(strings.ToLower(parts[1]), ".json")
}

func isMainTranscriptRel(relSlash string) bool {
	parts := strings.Split(relSlash, "/")
	return len(parts) == 3 && strings.EqualFold(parts[0], "projects") && strings.HasSuffix(strings.ToLower(parts[2]), ".jsonl")
}

func isSubagentMetaRel(relSlash string) bool {
	parts := strings.Split(relSlash, "/")
	return len(parts) == 5 &&
		strings.EqualFold(parts[0], "projects") &&
		strings.EqualFold(parts[3], "subagents") &&
		strings.HasPrefix(parts[4], "agent-") &&
		strings.HasSuffix(strings.ToLower(parts[4]), ".meta.json")
}

func isSubagentTranscriptRel(relSlash string) bool {
	parts := strings.Split(relSlash, "/")
	return len(parts) == 5 &&
		strings.EqualFold(parts[0], "projects") &&
		strings.EqualFold(parts[3], "subagents") &&
		strings.HasPrefix(parts[4], "agent-") &&
		strings.HasSuffix(strings.ToLower(parts[4]), ".jsonl")
}

func sessionIDFromTranscriptPath(path string) string {
	base := filepath.Base(path)
	return strings.TrimSuffix(base, filepath.Ext(base))
}

func parseSubagentRelIDs(relSlash string) (sessionID, subagentID string) {
	parts := strings.Split(relSlash, "/")
	if len(parts) != 5 {
		return "", ""
	}
	return parts[2], extractAgentIDFromFilename(parts[4])
}

func extractAgentIDFromFilename(name string) string {
	if !strings.HasPrefix(name, "agent-") {
		return ""
	}
	s := strings.TrimPrefix(name, "agent-")
	s = strings.TrimSuffix(s, ".meta.json")
	s = strings.TrimSuffix(s, ".jsonl")
	return strings.TrimSpace(s)
}

func (a *Adapter) emit(ctx context.Context, out chan<- domain.SessionEvent, ev domain.SessionEvent) {
	ev.Source = a.opts.SourceName
	if ev.QuotaUpdate != nil {
		ev.QuotaUpdate.Scope = a.opts.SourceName
		ev.QuotaUpdate.ID = "native:" + a.opts.SourceName + ":rate_limit"
	}
	select {
	case out <- ev:
	case <-ctx.Done():
	}
}

// ScanHistoricalRequests 以纯只读流式方式扫描 Claude projects/（严格跳过 transcripts/）提取指定时间窗口内的请求明细
func ScanHistoricalRequests(
	ctx context.Context,
	rootDir string,
	sourceName string,
	since time.Time,
	customPricing []domain.ModelPricingRule,
) ([]domain.RequestMetricView, error) {
	realRoot, err := ingestion.ResolveRealPath(rootDir)
	if err != nil || realRoot == "" {
		return nil, nil
	}
	if strings.TrimSpace(sourceName) == "" {
		sourceName = "claude"
	}
	projectsDir := filepath.Join(realRoot, "projects")
	if info, statErr := os.Stat(projectsDir); statErr != nil || !info.IsDir() {
		return nil, nil
	}

	var results []domain.RequestMetricView
	_ = filepath.WalkDir(projectsDir, func(path string, d fs.DirEntry, walkErr error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if walkErr != nil {
			return nil
		}
		if d.IsDir() {
			if strings.EqualFold(d.Name(), "transcripts") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(strings.ToLower(d.Name()), ".jsonl") {
			return nil
		}
		fi, infoErr := d.Info()
		if infoErr != nil {
			return nil
		}
		// 文件最后修改时间早于起始时间窗口时直接跳过，避免扫描大量历史冷数据
		if !since.IsZero() && fi.ModTime().Before(since) {
			return nil
		}

		rel, relErr := filepath.Rel(realRoot, path)
		if relErr != nil {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		var sessionID, subID string
		if isMainTranscriptRel(relSlash) {
			sessionID = sessionIDFromTranscriptPath(path)
		} else if isSubagentTranscriptRel(relSlash) {
			sessionID, subID = parseSubagentRelIDs(relSlash)
			if !ingestion.WithinRoot(realRoot, filepath.Dir(filepath.Dir(path))+".jsonl", false) {
				return nil
			}
		} else {
			return nil
		}
		if sessionID == "" {
			return nil
		}

		items := scanSingleClaudeFile(ctx, realRoot, path, sourceName, sessionID, subID, fi.ModTime(), since, customPricing)
		results = append(results, items...)
		return nil
	})
	return results, nil
}

func scanSingleClaudeFile(
	ctx context.Context,
	root string,
	path string,
	sourceName string,
	sessionID string,
	subagentID string,
	modTime time.Time,
	since time.Time,
	customPricing []domain.ModelPricingRule,
) []domain.RequestMetricView {
	f, err := ingestion.OpenLog(root, path)
	if err != nil {
		return nil
	}
	defer f.Close()

	// 顺带读取子 Agent meta.json 名称（若存在）
	subName := subagentID
	if subagentID != "" {
		metaPath := strings.TrimSuffix(path, ".jsonl") + ".meta.json"
		if data, readErr := ingestion.ReadLog(root, metaPath); readErr == nil {
			if ev, parseErr := ParseSubagentMeta(data, sessionID, subagentID, modTime); parseErr == nil && ev != nil && ev.Subagent != nil && ev.Subagent.Name != "" {
				subName = ev.Subagent.Name
			}
		}
	}

	sessionName := filepath.Base(filepath.Dir(path))
	if subagentID != "" {
		sessionName = filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(path))))
	}
	corr := NewRequestCorrelator()
	byID := make(map[string]domain.RequestMetricView)
	order := make([]string, 0, 32)
	lctx := LineContext{
		SessionID:    sessionID,
		SubagentID:   subagentID,
		LogPath:      path,
		FallbackTime: modTime,
	}

	// 使用 bufio.Reader.ReadBytes('\n') 兼容超长单行，严禁使用 bufio.Scanner
	reader := bufio.NewReaderSize(f, 64*1024)
	for {
		if ctx.Err() != nil {
			break
		}
		chunk, readErr := reader.ReadBytes('\n')
		if len(chunk) > 0 {
			line := bytes.TrimPrefix(bytes.TrimRight(chunk, "\r\n"), []byte{0xEF, 0xBB, 0xBF})
			if len(bytes.TrimSpace(line)) > 0 {
				events := ParseTranscriptLineWithCorrelator(line, lctx, corr)
				for _, ev := range events {
					if ev.Type == domain.EventSessionMeta && ev.Meta != nil && ev.Meta.Name != "" && subagentID == "" {
						sessionName = ev.Meta.Name
					}
					if ev.Type == domain.EventRequestMetric && ev.RequestMetric != nil {
						rm := ev.RequestMetric
						ts := ev.Timestamp
						if !since.IsZero() && ts.Before(since) {
							continue
						}
						costUSD, hasCost := domain.EstimateCostUSDWithRules(
							rm.Model,
							customPricing,
							rm.InputTokens,
							rm.CacheCreationTokens,
							rm.CacheReadTokens,
							rm.OutputTokens,
						)
						tps, tpsApprox := domain.CalculateTokensPerSec(rm.OutputTokens, rm.TotalDurationMs, rm.TTFTMs, rm.TTFTApproximate)
						key := rm.RequestID
						if _, exists := byID[key]; !exists {
							order = append(order, key)
						}
						byID[key] = domain.RequestMetricView{
							ID:                  key,
							SessionID:           sessionID,
							SessionName:         sessionName,
							Source:              sourceName,
							SubagentID:          subagentID,
							SubagentName:        subName,
							IsSubagent:          subagentID != "" || rm.IsSubagent,
							Model:               rm.Model,
							TimestampMs:         ts.UnixMilli(),
							TotalDurationMs:     rm.TotalDurationMs,
							TTFTMs:              rm.TTFTMs,
							TTFTApproximate:     rm.TTFTApproximate,
							ThinkingMs:          rm.ThinkingMs,
							ToolStreamMs:        rm.ToolStreamMs,
							TokensPerSec:        tps,
							TokensPerSecApprox:  tpsApprox,
							InputTokens:         rm.InputTokens,
							CacheCreationTokens: rm.CacheCreationTokens,
							CacheReadTokens:     rm.CacheReadTokens,
							OutputTokens:        rm.OutputTokens,
							CostUSD:             costUSD,
							HasCost:             hasCost,
							Status:              rm.Status,
							ErrorSummary:        rm.ErrorSummary,
						}
					}
				}
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			break
		}
	}

	out := make([]domain.RequestMetricView, 0, len(order))
	for _, k := range order {
		item := byID[k]
		if item.SessionName == "" {
			item.SessionName = sessionName
		}
		out = append(out, item)
	}
	return out
}
func readDirInRoot(root, path string) ([]os.DirEntry, error) {
	if !ingestion.WithinRoot(root, path, true) {
		return nil, os.ErrPermission
	}
	return os.ReadDir(path)
}

func validSessionSegment(id string) bool {
	return id != "" && id != "." && !strings.Contains(id, "..") && !strings.ContainsAny(id, `/\:`) && filepath.IsLocal(id)
}
