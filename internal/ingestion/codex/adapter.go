package codex

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/domain"
	"github.com/ZhaoJun233/sidexis/internal/errcluster"
	"github.com/ZhaoJun233/sidexis/internal/ingestion"
)

const (
	defaultRecentWindow      = 24 * time.Hour
	defaultMaxRecentRollouts = 12
)

// Options 配置 Codex CLI 只读日志适配器
type Options struct {
	RootDir           string
	SourceName        string
	PollInterval      time.Duration
	RecentWindow      time.Duration
	MaxRecentRollouts int
}

// Adapter 负责只读发现并实时增量消费本机 Codex CLI 会话 rollout JSONL 日志
type Adapter struct {
	opts Options
}

// NewAdapter 创建 Codex CLI 日志适配器
func NewAdapter(opts Options) *Adapter {
	if strings.TrimSpace(opts.SourceName) == "" {
		opts.SourceName = "codex"
	}
	if opts.PollInterval <= 0 {
		opts.PollInterval = ingestion.DefaultPollInterval
	}
	if opts.RecentWindow <= 0 {
		opts.RecentWindow = defaultRecentWindow
	}
	if opts.MaxRecentRollouts <= 0 {
		opts.MaxRecentRollouts = defaultMaxRecentRollouts
	}
	return &Adapter{opts: opts}
}

// Name 返回适配器唯一标识
func (a *Adapter) Name() string {
	return a.opts.SourceName
}

// Start 启动符号链接感知监听与 Codex sessions/**/*.jsonl 增量消费循环
func (a *Adapter) Start(ctx context.Context, out chan<- domain.SessionEvent) error {
	tailPool := ingestion.NewTailPool()
	trackedFiles := make(map[string]struct{})
	fileSessionIDs := make(map[string]string)
	trackers := make(map[string]*RolloutTracker)

	realRoot, _ := ingestion.ResolveRealPath(a.opts.RootDir)
	if realRoot != "" {
		a.initialDiscovery(ctx, realRoot, out, tailPool, trackedFiles, fileSessionIDs, trackers)
	}

	watchCh := make(chan ingestion.WatchEvent, 128)
	watcher := ingestion.NewWatcher(ingestion.WatcherOptions{
		RootDir:      a.opts.RootDir,
		PollInterval: a.opts.PollInterval,
		SkipDir:      shouldSkipCodexDir,
		MatchFile:    shouldMatchCodexFile,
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
			_, isTracked := trackedFiles[ev.Path]
			if !isTracked && time.Since(ev.ModTime) > a.opts.RecentWindow {
				continue
			}
			trackedFiles[ev.Path] = struct{}{}
			a.consumeFile(ctx, ev.Path, ev.ModTime, tailPool, fileSessionIDs, trackers, out)
		}
	}
}

func (a *Adapter) initialDiscovery(
	ctx context.Context,
	realRoot string,
	out chan<- domain.SessionEvent,
	tailPool *ingestion.TailPool,
	trackedFiles map[string]struct{},
	fileSessionIDs map[string]string,
	trackers map[string]*RolloutTracker,
) {
	sessionsDir := filepath.Join(realRoot, "sessions")
	type candidate struct {
		path    string
		modTime time.Time
	}
	var list []candidate
	_ = filepath.WalkDir(sessionsDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() {
			return nil
		}
		if !strings.HasSuffix(strings.ToLower(d.Name()), ".jsonl") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		if time.Since(info.ModTime()) > a.opts.RecentWindow {
			return nil
		}
		list = append(list, candidate{path: path, modTime: info.ModTime()})
		return nil
	})

	sort.Slice(list, func(i, j int) bool {
		return list[i].modTime.After(list[j].modTime)
	})
	if len(list) > a.opts.MaxRecentRollouts {
		list = list[:a.opts.MaxRecentRollouts]
	}

	for _, c := range list {
		trackedFiles[c.path] = struct{}{}
		a.consumeFile(ctx, c.path, c.modTime, tailPool, fileSessionIDs, trackers, out)
	}
}

func (a *Adapter) consumeFile(
	ctx context.Context,
	path string,
	modTime time.Time,
	tailPool *ingestion.TailPool,
	fileSessionIDs map[string]string,
	trackers map[string]*RolloutTracker,
	out chan<- domain.SessionEvent,
) {
	lines, rotated, err := tailPool.ReadBatch(a.opts.RootDir, path)
	if rotated {
		delete(fileSessionIDs, path)
		delete(trackers, path)
	}
	if err != nil || len(lines) == 0 {
		return
	}

	sid := fileSessionIDs[path]
	if sid == "" {
		sid = fallbackSessionID(path)
	}
	tracker := trackers[path]
	if tracker == nil {
		tracker = NewRolloutTracker()
		trackers[path] = tracker
	}

	for _, line := range lines {
		parsed, detectedSID := ParseRolloutLineWithTracker(line, a.opts.SourceName, sid, path, modTime, tracker)
		if detectedSID != "" {
			sid = detectedSID
			fileSessionIDs[path] = sid
		}
		for _, ev := range parsed {
			select {
			case out <- ev:
			case <-ctx.Done():
				return
			}
		}
	}
}

// RolloutTracker 维护单文件的回合、步骤时间与请求去重状态。
type RolloutTracker struct {
	currentModel     string // 仅在没有可信回合时使用的缺时刻初值
	lastStepTime     time.Time
	lastRequestID    string
	sessionID        string
	inputs           map[string]domain.InputAllocation
	cumulative       domain.InputAllocation
	cumulativeAt     time.Time
	cumulativeOutput int64
	seenResponses    map[string]*domain.RequestMetricPayload
	modelHistory     domain.TurnModels
}

// NewRolloutTracker 创建单文件 Codex 耗时与去重追踪器
func NewRolloutTracker() *RolloutTracker {
	return &RolloutTracker{
		inputs:        make(map[string]domain.InputAllocation),
		seenResponses: make(map[string]*domain.RequestMetricPayload),
	}
}

func (t *RolloutTracker) advanceStep(at time.Time) {
	if t != nil && at.After(t.lastStepTime) {
		t.lastStepTime = at
	}
}

func (t *RolloutTracker) rememberTurn(model string, at time.Time) {
	if t == nil {
		return
	}
	t.advanceStep(at)
	model = strings.TrimSpace(model)
	if model == "" {
		return
	}
	if at.IsZero() {
		if len(t.modelHistory) == 0 {
			t.currentModel = model
		}
		return
	}
	t.modelHistory.Record(at, model)
}

func (t *RolloutTracker) modelAt(at time.Time) string {
	if t == nil {
		return ""
	}
	return t.modelHistory.At(at, t.currentModel)
}

// 终态可补缺省模型，但只能按同号计量时刻查找回合，不能借用完成时的模型。
func (t *RolloutTracker) resolveUsage(m *domain.RequestMetricPayload) {
	if t == nil || m.Model != "" && !m.InferredModel {
		return
	}
	if prev := t.seenResponses[m.RequestID]; m.UsageAt.IsZero() && prev != nil {
		m.UsageAt = prev.UsageAt
	}
	if !m.UsageAt.IsZero() {
		m.Model = t.modelAt(m.UsageAt)
		m.InferredModel = m.Model != ""
	}
}

type rawCodexRow struct {
	Timestamp string          `json:"timestamp"`
	Type      string          `json:"type"`
	Payload   json.RawMessage `json:"payload"`
}

// ParseRolloutLine 无状态解析单行 Codex rollout JSONL，坏行或未知类型静默跳过
func ParseRolloutLine(line []byte, sourceName, fallbackSID, logPath string, fallbackTime time.Time) ([]domain.SessionEvent, string) {
	return ParseRolloutLineWithTracker(line, sourceName, fallbackSID, logPath, fallbackTime, nil)
}

// ParseRolloutLineWithTracker 结合单文件追踪器解析 Codex rollout JSONL（支持 rate_limits、token_usage_record 1:1 去重与 task_complete TTFT）
func ParseRolloutLineWithTracker(line []byte, sourceName, fallbackSID, logPath string, fallbackTime time.Time, tracker *RolloutTracker) ([]domain.SessionEvent, string) {
	events, sid := parseRollout(line, sourceName, fallbackSID, logPath, fallbackTime, tracker)
	for i := range events {
		events[i].SetAdapterIdentity("codex", "")
	}
	return events, sid
}

func parseRollout(line []byte, sourceName, fallbackSID, logPath string, fallbackTime time.Time, tracker *RolloutTracker) ([]domain.SessionEvent, string) {
	trimmed := bytes.TrimSpace(line)
	if len(trimmed) == 0 {
		return nil, ""
	}
	var row rawCodexRow
	if err := json.Unmarshal(trimmed, &row); err != nil {
		return nil, ""
	}
	var originalTime time.Time
	ts := fallbackTime
	if row.Timestamp != "" {
		if parsed, err := time.Parse(time.RFC3339Nano, row.Timestamp); err == nil {
			originalTime = parsed
			ts = parsed
		}
	}
	if ts.IsZero() {
		ts = time.Now()
	}

	switch row.Type {
	case "session_meta":
		var p struct {
			ID            string `json:"id"`
			SessionID     string `json:"session_id"`
			CWD           string `json:"cwd"`
			Model         string `json:"model"`
			ModelProvider string `json:"model_provider"`
			ContextWindow int    `json:"context_window"`
		}
		if err := json.Unmarshal(row.Payload, &p); err != nil {
			return nil, ""
		}
		sid := strings.TrimSpace(p.SessionID)
		if sid == "" {
			sid = strings.TrimSpace(p.ID)
		}
		if sid == "" {
			sid = fallbackSID
		}
		projName := ""
		if p.CWD != "" {
			projName = filepath.Base(p.CWD)
		}
		if tracker != nil {
			if tracker.sessionID != "" && tracker.sessionID != sid {
				*tracker = *NewRolloutTracker()
			}
			tracker.sessionID = sid
			tracker.rememberTurn(p.Model, originalTime)
		}
		events := []domain.SessionEvent{
			{
				ID:        fmt.Sprintf("codex-meta-%s-%d", sid, ts.UnixNano()),
				Source:    sourceName,
				SessionID: sid,
				Type:      domain.EventSessionMeta,
				Timestamp: ts,
				Meta: &domain.SessionMetaPayload{
					Name:               projName,
					ProjectName:        projName,
					ProjectPath:        p.CWD,
					LogPath:            logPath,
					ModelTimeEstimated: originalTime.IsZero(),
					Model:              strings.TrimSpace(p.Model),
					StartedAt:          ts,
				},
			},
		}
		if p.ContextWindow > 0 {
			events = append(events, domain.SessionEvent{
				ID:        fmt.Sprintf("codex-win-%s-%d", sid, ts.UnixNano()),
				Source:    sourceName,
				SessionID: sid,
				Type:      domain.EventCostState,
				Timestamp: ts,
				CostState: &domain.CostStatePayload{
					ModelTimeEstimated: originalTime.IsZero(),
					Model:              strings.TrimSpace(p.Model),
					ContextWindow:      p.ContextWindow,
				},
			})
		}
		return events, sid

	case "turn_context":
		var p struct {
			CWD   string `json:"cwd"`
			Model string `json:"model"`
		}
		if err := json.Unmarshal(row.Payload, &p); err != nil {
			return nil, ""
		}
		if p.CWD == "" && p.Model == "" {
			return nil, ""
		}
		tracker.rememberTurn(p.Model, originalTime)
		projName := ""
		if p.CWD != "" {
			projName = filepath.Base(p.CWD)
		}
		return []domain.SessionEvent{
			{
				ID:        fmt.Sprintf("codex-turn-%s-%d", fallbackSID, ts.UnixNano()),
				Source:    sourceName,
				SessionID: fallbackSID,
				Type:      domain.EventSessionMeta,
				Timestamp: ts,
				Meta: &domain.SessionMetaPayload{
					Name:               projName,
					ProjectName:        projName,
					ProjectPath:        p.CWD,
					LogPath:            logPath,
					ModelTimeEstimated: originalTime.IsZero(),
					Model:              strings.TrimSpace(p.Model),
				},
			},
		}, ""

	case "token_usage_record":
		// Codex 单次 LLM API 调用记录，严格按 response_id 做 1:1 去重
		return parseCodexTokenUsageRecord(row.Payload, sourceName, fallbackSID, ts, originalTime.IsZero(), tracker), ""

	case "event_msg":
		var p struct {
			Type               string          `json:"type"`
			ModelContextWindow int             `json:"model_context_window"`
			Error              json.RawMessage `json:"error"`
			StatusCode         json.RawMessage `json:"status_code"`
			StatusCamel        json.RawMessage `json:"statusCode"`
			Message            string          `json:"message"`
			TimeToFirstTokenMs int64           `json:"time_to_first_token_ms"`
			DurationMs         int64           `json:"duration_ms"`
			ResponseID         string          `json:"response_id"`
			Model              string          `json:"model"`
			RateLimits         *struct {
				Primary   *rawCodexRateLimitWindow `json:"primary"`
				Secondary *rawCodexRateLimitWindow `json:"secondary"`
			} `json:"rate_limits"`
			Info *struct {
				ModelContextWindow int `json:"model_context_window"`
				LastTokenUsage     *struct {
					InputTokens           int64 `json:"input_tokens"`
					CachedInputTokens     int64 `json:"cached_input_tokens"`
					CacheWriteInputTokens int64 `json:"cache_write_input_tokens"`
					OutputTokens          int64 `json:"output_tokens"`
				} `json:"last_token_usage"`
				TotalTokenUsage *struct {
					InputTokens           int64 `json:"input_tokens"`
					CachedInputTokens     int64 `json:"cached_input_tokens"`
					CacheWriteInputTokens int64 `json:"cache_write_input_tokens"`
					OutputTokens          int64 `json:"output_tokens"`
				} `json:"total_token_usage"`
				RateLimits *struct {
					Primary   *rawCodexRateLimitWindow `json:"primary"`
					Secondary *rawCodexRateLimitWindow `json:"secondary"`
				} `json:"rate_limits"`
			} `json:"info"`
		}
		if err := json.Unmarshal(row.Payload, &p); err != nil {
			return nil, ""
		}
		switch p.Type {
		case "error":
			status, code, summary := codexStatus("error", p.Error, p.StatusCode, p.StatusCamel)
			if summary == "" {
				summary = domain.ErrorSummary(strings.TrimSpace(p.Message))
				if domain.IsRateLimit(code, summary) {
					status = "rate_limited"
				}
			}
			ev := domain.SessionEvent{ID: fmt.Sprintf("codex-error-%s-%d", fallbackSID, ts.UnixNano()), Source: sourceName, SessionID: fallbackSID, Timestamp: ts, Type: domain.EventError, Error: &domain.ErrorPayload{HTTPCode: code, Message: summary}}
			if strings.TrimSpace(p.ResponseID) == "" {
				return []domain.SessionEvent{ev}, ""
			}
			model := strings.TrimSpace(p.Model)
			if model == "" {
				model = tracker.modelAt(ts)
			}
			metric := domain.SessionEvent{ID: ev.ID + "-metric", Source: sourceName, SessionID: fallbackSID, Timestamp: ts, Type: domain.EventRequestMetric, RequestMetric: &domain.RequestMetricPayload{InclusiveInput: true, InferredModel: strings.TrimSpace(p.Model) == "" && model != "", RequestID: strings.TrimSpace(p.ResponseID), Model: model, CompletedAt: ts, TotalDurationMs: p.DurationMs, Status: status, HTTPCode: code, ErrorSummary: summary}}
			metric.RequestMetric.ModelTimeEstimated = originalTime.IsZero()
			metric.RequestMetric.EstimatedEnd = originalTime.IsZero()
			tracker.resolveUsage(metric.RequestMetric)
			return []domain.SessionEvent{ev, metric}, ""
		case "token_usage_record":
			return parseCodexTokenUsageRecord(row.Payload, sourceName, fallbackSID, ts, originalTime.IsZero(), tracker), ""

		case "token_count":
			var events []domain.SessionEvent
			// 解析 Codex 原生 rate_limits（主/副窗口额度与重置时间）
			rl := p.RateLimits
			if rl == nil && p.Info != nil {
				rl = p.Info.RateLimits
			}
			if rl != nil {
				if rl.Primary != nil {
					if qev := buildCodexQuotaEvent(sourceName, fallbackSID, "primary", "主窗口", rl.Primary, ts); qev != nil {
						events = append(events, *qev)
					}
				}
				if rl.Secondary != nil {
					if qev := buildCodexQuotaEvent(sourceName, fallbackSID, "secondary", "副窗口", rl.Secondary, ts); qev != nil {
						events = append(events, *qev)
					}
				}
			}

			if p.Info == nil {
				return events, ""
			}
			// 有累计时末笔只更新当前水位；时间戳变化不是另一笔消费。
			if u := p.Info.LastTokenUsage; u != nil {
				input, read, write := (domain.InputAllocation{Total: u.InputTokens, Read: u.CachedInputTokens, Write: u.CacheWriteInputTokens}).Split()
				var message string
				if p.Info.TotalTokenUsage == nil {
					message = strings.TrimSpace(p.ResponseID)
					if message == "" {
						message = fmt.Sprintf("codex-msg-%d", ts.UnixNano())
					}
				}
				events = append(events, domain.SessionEvent{
					ID: fmt.Sprintf("codex-tok-%s-%d", fallbackSID, ts.UnixNano()), Source: sourceName, SessionID: fallbackSID,
					Type: domain.EventTokenUsage, Timestamp: ts,
					TokenUsage: &domain.TokenUsagePayload{ModelTimeEstimated: originalTime.IsZero(), InclusiveInput: true, MessageID: message, Model: p.Model, InputTokens: input, CacheCreationTokens: write,
						CacheReadTokens: read, OutputTokens: max(0, u.OutputTokens), NativeContextWindow: p.Info.ModelContextWindow},
				})
			}
			if t := p.Info.TotalTokenUsage; t != nil {
				// 同代累计回退或重放不新增消费，换会话或文件重建追踪器。
				observed := domain.InputAllocation{Total: t.InputTokens, Read: t.CachedInputTokens, Write: t.CacheWriteInputTokens}
				output := max(0, t.OutputTokens)
				if tracker != nil && (tracker.cumulativeAt.IsZero() || !originalTime.Before(tracker.cumulativeAt)) {
					// 估时初值不能垫高首次可信累计，旧行也不能污染下一次同代合并。
					if tracker.cumulativeAt.IsZero() && !originalTime.IsZero() {
						tracker.cumulative, tracker.cumulativeOutput = domain.InputAllocation{}, 0
					}
					tracker.cumulativeAt = originalTime
					if observed.Total >= tracker.cumulative.Total {
						tracker.cumulative = tracker.cumulative.Merge(observed)
					}
					observed = tracker.cumulative
					tracker.cumulativeOutput = max(tracker.cumulativeOutput, output)
					output = tracker.cumulativeOutput
				}
				input, read, write := observed.Split()
				events = append(events, domain.SessionEvent{
					ID: fmt.Sprintf("codex-tot-%s-%d", fallbackSID, ts.UnixNano()), Source: sourceName, SessionID: fallbackSID,
					Type: domain.EventCostState, Timestamp: ts,
					CostState: &domain.CostStatePayload{ModelTimeEstimated: originalTime.IsZero(), InclusiveInput: true, Model: p.Model, ContextWindow: p.Info.ModelContextWindow,
						InputTokens: input, CacheCreationTokens: write, CacheReadTokens: read, OutputTokens: output},
				})
			}
			return events, ""

		case "task_complete":
			// 同号完成事件可补齐实测耗时；无请求号时只沿用原有首字回填规则。
			if tracker != nil && (p.TimeToFirstTokenMs > 0 || p.DurationMs > 0 && strings.TrimSpace(p.ResponseID) != "") {
				targetID := strings.TrimSpace(p.ResponseID)
				if targetID == "" {
					targetID = tracker.lastRequestID
				}
				if targetID != "" {
					if rec, ok := tracker.seenResponses[targetID]; ok {
						if p.TimeToFirstTokenMs > 0 {
							rec.TTFTMs = p.TimeToFirstTokenMs
							rec.TTFTApproximate = false
						}
						if p.DurationMs > 0 && (rec.TotalDurationMs <= 0 || rec.EstimatedDuration) {
							rec.TotalDurationMs, rec.EstimatedDuration = p.DurationMs, false
						}
						copied := *rec
						copied.ModelInherited = true
						copied.ModelTimeEstimated = rec.EstimatedEnd
						tracker.resolveUsage(&copied)
						return []domain.SessionEvent{
							{
								ID:            fmt.Sprintf("codex-ttft-%s-%d", targetID, ts.UnixNano()),
								Source:        sourceName,
								SessionID:     fallbackSID,
								Type:          domain.EventRequestMetric,
								Timestamp:     rec.CompletedAt,
								RequestMetric: &copied,
							},
						}, ""
					}
				}
			}

		case "task_started":
			tracker.advanceStep(originalTime)
			if p.ModelContextWindow > 0 {
				return []domain.SessionEvent{
					{
						ID:        fmt.Sprintf("codex-tstart-%s-%d", fallbackSID, ts.UnixNano()),
						Source:    sourceName,
						SessionID: fallbackSID,
						Type:      domain.EventCostState,
						Timestamp: ts,
						CostState: &domain.CostStatePayload{
							ModelTimeEstimated: originalTime.IsZero(),
							ContextWindow:      p.ModelContextWindow,
						},
					},
				}, ""
			}
		case "user_message":
			tracker.advanceStep(originalTime)
			if text := strings.TrimSpace(p.Message); text != "" {
				return []domain.SessionEvent{
					{
						ID:        fmt.Sprintf("codex-up-%s-%d", fallbackSID, ts.UnixNano()),
						Source:    sourceName,
						SessionID: fallbackSID,
						Type:      domain.EventUserPrompt,
						Timestamp: ts,
						UserPrompt: &domain.UserPromptPayload{
							Text: text,
						},
					},
				}, ""
			}
		}

	case "response_item":
		var p struct {
			Type      string          `json:"type"`
			Role      string          `json:"role"`
			Name      string          `json:"name"`
			CallID    string          `json:"call_id"`
			Arguments string          `json:"arguments"`
			Input     string          `json:"input"`
			IsError   bool            `json:"is_error"`
			ExitCode  int             `json:"exit_code"`
			Output    string          `json:"output"`
			Content   json.RawMessage `json:"content"`
		}
		if err := json.Unmarshal(row.Payload, &p); err != nil {
			return nil, ""
		}
		switch p.Type {
		case "function_call", "custom_tool_call":
			rawIn := p.Arguments
			if rawIn == "" {
				rawIn = p.Input
			}
			summary := truncateCodexText(firstCodexLine(rawIn), 120)
			if summary == "" {
				summary = p.Name
			}
			return []domain.SessionEvent{
				{
					ID:        fmt.Sprintf("codex-tc-%s-%d", fallbackSID, ts.UnixNano()),
					Source:    sourceName,
					SessionID: fallbackSID,
					Type:      domain.EventToolCall,
					Timestamp: ts,
					ToolCall: &domain.ToolCallPayload{
						ToolUseID: p.CallID,
						ToolName:  p.Name,
						Summary:   summary,
						RawInput:  rawIn,
					},
				},
			}, ""

		case "function_call_output", "custom_tool_call_output":
			summary := truncateCodexText(firstCodexLine(p.Output), 120)
			if summary == "" {
				summary = "工具执行完成"
			}
			return []domain.SessionEvent{
				{
					ID:        fmt.Sprintf("codex-tr-%s-%d", fallbackSID, ts.UnixNano()),
					Source:    sourceName,
					SessionID: fallbackSID,
					Type:      domain.EventToolResult,
					Timestamp: ts,
					ToolResult: &domain.ToolResultPayload{
						ToolUseID: p.CallID,
						Summary:   summary,
						IsError:   p.IsError || p.ExitCode != 0,
						RawOutput: p.Output,
					},
				},
			}, ""

		case "message":
			if p.Role == "user" {
				if text := extractCodexMessageText(p.Content); text != "" {
					return []domain.SessionEvent{
						{
							ID:        fmt.Sprintf("codex-msg-%s-%d", fallbackSID, ts.UnixNano()),
							Source:    sourceName,
							SessionID: fallbackSID,
							Type:      domain.EventUserPrompt,
							Timestamp: ts,
							UserPrompt: &domain.UserPromptPayload{
								Text: text,
							},
						},
					}, ""
				}
			}
		}

	case "compacted":
		return []domain.SessionEvent{
			{
				ID:        fmt.Sprintf("codex-cmp-%s-%d", fallbackSID, ts.UnixNano()),
				Source:    sourceName,
				SessionID: fallbackSID,
				Type:      domain.EventCompact,
				Timestamp: ts,
				Compact:   &domain.CompactPayload{TimeEstimated: originalTime.IsZero(), Summary: "Codex 会话上下文已压缩"},
			},
		}, ""
	}

	return nil, ""
}

func shouldSkipCodexDir(relSlash string) bool {
	if relSlash == "" || relSlash == "." {
		return false
	}
	parts := strings.Split(relSlash, "/")
	return !strings.EqualFold(parts[0], "sessions")
}

func shouldMatchCodexFile(relSlash string) bool {
	lower := strings.ToLower(relSlash)
	return strings.HasPrefix(lower, "sessions/") && strings.HasSuffix(lower, ".jsonl")
}

func fallbackSessionID(path string) string {
	base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	return strings.TrimPrefix(base, "rollout-")
}

func extractCodexMessageText(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return ""
	}
	if trimmed[0] == '[' {
		var parts []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if err := json.Unmarshal(trimmed, &parts); err == nil {
			for _, p := range parts {
				t := strings.TrimSpace(p.Text)
				if t != "" && !strings.HasPrefix(t, "<") {
					return t
				}
			}
		}
	}
	return ""
}

func firstCodexLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			return t
		}
	}
	return ""
}

func truncateCodexText(s string, maxRunes int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= maxRunes {
		return string(r)
	}
	return string(r[:maxRunes]) + "…"
}

type rawCodexRateLimitWindow struct {
	UsedPercent    float64         `json:"used_percent"`
	WindowMinutes  int             `json:"window_minutes"`
	ResetsAt       json.RawMessage `json:"resets_at"`
	ResetsInSecond int64           `json:"resets_in_seconds"`
}

func buildCodexQuotaEvent(sourceName, sessionID, slot, defaultLabel string, w *rawCodexRateLimitWindow, ts time.Time) *domain.SessionEvent {
	if w == nil {
		return nil
	}
	usedPct := w.UsedPercent
	if usedPct < 0 {
		usedPct = 0
	}
	ratio := usedPct / 100.0
	remaining := 100.0 - usedPct
	if remaining < 0 {
		remaining = 0
	}
	label := fmt.Sprintf("Codex %s", defaultLabel)
	if w.WindowMinutes > 0 {
		if w.WindowMinutes >= 60 && w.WindowMinutes%60 == 0 {
			hours := w.WindowMinutes / 60
			if hours >= 24 && hours%24 == 0 {
				label = fmt.Sprintf("Codex %dd 额度", hours/24)
			} else {
				label = fmt.Sprintf("Codex %dh 额度", hours)
			}
		} else {
			label = fmt.Sprintf("Codex %dm 额度", w.WindowMinutes)
		}
	}

	var resetAtMs int64
	if parsed := parseCodexResetTime(w.ResetsAt); !parsed.IsZero() {
		resetAtMs = parsed.UnixMilli()
	} else if w.ResetsInSecond > 0 {
		resetAtMs = ts.Add(time.Duration(w.ResetsInSecond) * time.Second).UnixMilli()
	}

	status := "ok"
	if ratio >= 0.95 {
		status = "critical"
	} else if ratio >= 0.80 {
		status = "warn"
	}

	return &domain.SessionEvent{
		ID:        fmt.Sprintf("codex-quota-%s-%d", slot, ts.UnixNano()),
		Source:    sourceName,
		SessionID: sessionID,
		Type:      domain.EventQuotaUpdate,
		Timestamp: ts,
		QuotaUpdate: &domain.QuotaUpdatePayload{
			ID:            fmt.Sprintf("native:%s:%s", sourceName, slot),
			Name:          label,
			Scope:         sourceName,
			ProviderKind:  "native",
			Unit:          "percent",
			Used:          usedPct,
			Limit:         100,
			Remaining:     remaining,
			Ratio:         ratio,
			ResetAtMs:     resetAtMs,
			WarnThreshold: 0.80,
			RedThreshold:  0.95,
			Status:        status,
			UpdatedAtMs:   ts.UnixMilli(),
		},
	}
}

func parseCodexResetTime(raw json.RawMessage) time.Time {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return time.Time{}
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err == nil {
			if t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(s)); err == nil {
				return t
			}
		}
		return time.Time{}
	}
	var num int64
	if err := json.Unmarshal(trimmed, &num); err == nil && num > 0 {
		if num > 1_000_000_000_000 {
			return time.UnixMilli(num)
		}
		return time.Unix(num, 0)
	}
	return time.Time{}
}

func codexStatus(status string, raw json.RawMessage, codes ...json.RawMessage) (string, int, string) {
	status = strings.ToLower(strings.TrimSpace(status))
	switch status {
	case "ok", "success", "completed", "succeeded":
		return "ok", 0, ""
	}
	var summary string
	if len(raw) > 0 && raw[0] == '{' {
		var failure struct {
			Message, Type            string
			Code, Status, StatusCode json.RawMessage
			Snake                    json.RawMessage `json:"status_code"`
		}
		if json.Unmarshal(raw, &failure) == nil {
			summary = failure.Message
			if summary == "" {
				summary = failure.Type
			}
			codes = append(codes, failure.Status, failure.StatusCode, failure.Snake)
			var tag string
			if json.Unmarshal(failure.Code, &tag) == nil && tag != "" {
				summary = tag + " " + summary
			}
		}
	} else if len(raw) > 0 && raw[0] == '"' {
		if json.Unmarshal(raw, &summary) != nil {
			summary = ""
		}
	}
	summary = domain.ErrorSummary(strings.TrimSpace(summary))
	var code int
	for _, v := range codes {
		var n int
		if json.Unmarshal(bytes.Trim(v, `"`), &n) == nil && n >= 400 && n < 600 {
			code = n
			break
		}
	}
	if status == "rate_limited" {
		return status, code, summary
	}
	if code > 0 || summary != "" || status == "error" || status == "failed" || status == "failure" {
		if domain.IsRateLimit(code, summary) {
			return "rate_limited", code, summary
		}
		return "error", code, summary
	}
	if status == "" {
		return "ok", 0, ""
	}
	return "unknown", 0, ""
}

func parseCodexTokenUsageRecord(raw json.RawMessage, sourceName, sessionID string, ts time.Time, estimated bool, tracker *RolloutTracker) []domain.SessionEvent {
	var rec struct {
		ResponseID            string          `json:"response_id"`
		Model                 string          `json:"model"`
		InputTokens           int64           `json:"input_tokens"`
		CachedInputTokens     int64           `json:"cached_input_tokens"`
		CacheWriteInputTokens int64           `json:"cache_write_input_tokens"`
		OutputTokens          int64           `json:"output_tokens"`
		DurationMs            int64           `json:"duration_ms"`
		TimeToFirstTokenMs    int64           `json:"time_to_first_token_ms"`
		Status                string          `json:"status"`
		StatusCode            json.RawMessage `json:"status_code"`
		StatusCamel           json.RawMessage `json:"statusCode"`
		Error                 json.RawMessage `json:"error"`
		Usage                 *struct {
			InputTokens           int64 `json:"input_tokens"`
			CachedInputTokens     int64 `json:"cached_input_tokens"`
			CacheWriteInputTokens int64 `json:"cache_write_input_tokens"`
			OutputTokens          int64 `json:"output_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &rec); err != nil {
		return nil
	}

	inTok := rec.InputTokens
	crTok := rec.CachedInputTokens
	ccTok := rec.CacheWriteInputTokens
	outTok := rec.OutputTokens
	if rec.Usage != nil {
		if rec.Usage.InputTokens > inTok {
			inTok = rec.Usage.InputTokens
		}
		if rec.Usage.CachedInputTokens > crTok {
			crTok = rec.Usage.CachedInputTokens
		}
		if rec.Usage.CacheWriteInputTokens > ccTok {
			ccTok = rec.Usage.CacheWriteInputTokens
		}
		if rec.Usage.OutputTokens > outTok {
			outTok = rec.Usage.OutputTokens
		}
	}
	input := domain.InputAllocation{Total: inTok, Read: crTok, Write: ccTok}

	reqID := strings.TrimSpace(rec.ResponseID)
	if reqID == "" {
		reqID = fmt.Sprintf("codex-resp-%d", ts.UnixNano())
	}
	model := strings.TrimSpace(rec.Model)
	if model == "" {
		model = tracker.modelAt(ts)
	}

	durMs := rec.DurationMs
	var startedAt time.Time
	if !estimated && durMs <= 0 && tracker != nil && !tracker.lastStepTime.IsZero() && ts.After(tracker.lastStepTime) {
		delta := ts.Sub(tracker.lastStepTime).Milliseconds()
		// 仅在合理单步区间内（<= 10 分钟）使用上下文步骤时间戳反推单步耗时
		if delta > 0 && delta <= 10*60*1000 {
			durMs = delta
			startedAt = tracker.lastStepTime
		}
	}
	if !estimated {
		tracker.advanceStep(ts)
	}

	ttftMs := rec.TimeToFirstTokenMs
	ttftApprox := ttftMs <= 0

	status, code, summary := codexStatus(rec.Status, rec.Error, rec.StatusCode, rec.StatusCamel)

	var usageAt time.Time
	if !estimated && (inTok > 0 || crTok > 0 || ccTok > 0 || outTok > 0) {
		usageAt = ts
	}
	if tracker != nil {
		input = tracker.inputs[reqID].Merge(input)
		tracker.inputs[reqID] = input
	}
	nonCachedIn, crTok, ccTok := input.Split()
	payload := &domain.RequestMetricPayload{
		ModelTimeEstimated:  estimated,
		EstimatedEnd:        estimated,
		UsageAt:             usageAt,
		InferredModel:       strings.TrimSpace(rec.Model) == "" && model != "",
		InclusiveInput:      true,
		RequestID:           reqID,
		Model:               model,
		StartedAt:           startedAt,
		CompletedAt:         ts,
		EstimatedDuration:   !startedAt.IsZero(),
		TotalDurationMs:     durMs,
		TTFTMs:              ttftMs,
		TTFTApproximate:     ttftApprox,
		InputTokens:         nonCachedIn,
		CacheCreationTokens: ccTok,
		CacheReadTokens:     crTok,
		OutputTokens:        outTok,
		Status:              status,
		HTTPCode:            code,
		ErrorSummary:        summary,
		IsSubagent:          false,
	}

	if tracker != nil {
		// 对外保留本行终态；只有后续计时补报需要继承胜出的完成证据。
		winner := payload
		if prev, exists := tracker.seenResponses[reqID]; exists {
			other := prev
			if domain.CompareRequestClock(domain.RequestStatus(status), ts, estimated, domain.RequestStatus(prev.Status), prev.CompletedAt, prev.EstimatedEnd) < 0 {
				winner, other = prev, payload
			}
			payload.TTFTMs, payload.TTFTApproximate = domain.RequestTTFT(winner.TTFTMs, winner.TTFTApproximate, other.TTFTMs, other.TTFTApproximate)
			payload.Model, payload.InferredModel, payload.UsageAt = domain.RequestModel(winner.Model, winner.InferredModel, winner.UsageAt, other.Model, other.InferredModel, other.UsageAt)
			payload.ModelInherited = !payload.InferredModel && payload.Model != strings.TrimSpace(rec.Model)
			tracker.resolveUsage(payload)
			payload.OutputTokens = max(payload.OutputTokens, prev.OutputTokens)
			payload.TotalDurationMs, payload.EstimatedDuration = domain.RequestDuration(payload.TotalDurationMs, payload.EstimatedDuration, prev.TotalDurationMs, prev.EstimatedDuration)
		}
		stored := *payload
		stored.Status, stored.HTTPCode, stored.ErrorSummary = winner.Status, winner.HTTPCode, winner.ErrorSummary
		stored.CompletedAt, stored.EstimatedEnd = winner.CompletedAt, winner.EstimatedEnd
		tracker.seenResponses[reqID] = &stored
		tracker.lastRequestID = reqID
	}

	return []domain.SessionEvent{
		{
			ID:            fmt.Sprintf("codex-req-%s-%d", reqID, ts.UnixNano()),
			Source:        sourceName,
			SessionID:     sessionID,
			Type:          domain.EventRequestMetric,
			Timestamp:     ts,
			RequestMetric: payload,
		},
	}
}

// HistoryTurns 在一次扫描内按来源和会话收齐真实回合，合流后再修正推断价格。
type HistoryTurns map[[2]string]domain.TurnModels

func (h HistoryTurns) Observe(source string, ev domain.SessionEvent) {
	if ev.Meta == nil || ev.Meta.ModelTimeEstimated || ev.Meta.Model == "" {
		return
	}
	key := [2]string{source, ev.SessionID}
	turns := h[key]
	turns.Record(ev.Timestamp, ev.Meta.Model)
	h[key] = turns
}

func (h HistoryTurns) Reprice(rows []domain.RequestMetricView, rules []domain.ModelPricingRule) {
	for i := range rows {
		r := &rows[i]
		if !r.InclusiveInput || r.UsageAt.IsZero() || r.Model != "" && !r.InferredModel || r.IsSubagent {
			continue
		}
		model := h[[2]string{r.SourceID, r.SessionID}].At(r.UsageAt, r.Model)
		if model != r.Model {
			r.Model, r.InferredModel = model, true
			r.CostUSD, r.HasCost = domain.EstimateCostUSDWithRules(model, rules, r.InputTokens, r.CacheCreationTokens, r.CacheReadTokens, r.OutputTokens)
		}
	}
}

// ScanHistoricalRequests 以纯只读流式方式扫描 Codex sessions/ 下指定时间窗口内的请求明细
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
		sourceName = "codex"
	}
	sessionsDir := filepath.Join(realRoot, "sessions")
	if info, statErr := os.Stat(sessionsDir); statErr != nil || !info.IsDir() {
		return nil, nil
	}

	var results []domain.RequestMetricView
	type requestKey struct{ session, id string }
	indices := make(map[requestKey]int)
	turns := make(HistoryTurns)
	_ = filepath.WalkDir(sessionsDir, func(path string, d fs.DirEntry, walkErr error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if walkErr != nil || d.IsDir() {
			return nil
		}
		if !strings.HasSuffix(strings.ToLower(d.Name()), ".jsonl") {
			return nil
		}
		fi, infoErr := d.Info()
		if infoErr != nil {
			return nil
		}
		scanSingleCodexFile(ctx, realRoot, path, sourceName, fi.ModTime(), customPricing, turns, func(row domain.RequestMetricView) {
			key := requestKey{row.SessionID, row.ID}
			if idx, ok := indices[key]; ok {
				results[idx] = domain.MergeRequestMetrics(row, results[idx], customPricing)
			} else {
				indices[key] = len(results)
				results = append(results, row)
			}
		})
		return nil
	})
	turns.Reprice(results, customPricing)
	return slices.DeleteFunc(results, func(row domain.RequestMetricView) bool { return row.CompletedAt.Before(since) }), nil
}

func scanSingleCodexFile(
	ctx context.Context,
	root string,
	path string,
	sourceName string,
	modTime time.Time,
	customPricing []domain.ModelPricingRule,
	turns HistoryTurns,
	visit func(domain.RequestMetricView),
) {
	f, err := ingestion.OpenLog(root, path)
	if err != nil {
		return
	}
	defer f.Close()

	sid := fallbackSessionID(path)
	sessionName := sid
	tracker := NewRolloutTracker()

	reader := bufio.NewReaderSize(f, 64*1024)
	for {
		if ctx.Err() != nil {
			break
		}
		chunk, readErr := reader.ReadBytes('\n')
		if len(chunk) > 0 {
			line := bytes.TrimPrefix(bytes.TrimRight(chunk, "\r\n"), []byte{0xEF, 0xBB, 0xBF})
			if len(bytes.TrimSpace(line)) > 0 {
				events, detectedSID := ParseRolloutLineWithTracker(line, sourceName, sid, path, modTime, tracker)
				if detectedSID != "" {
					sid = detectedSID
				}
				for _, ev := range events {
					turns.Observe("", ev)
					if ev.Type == domain.EventSessionMeta && ev.Meta != nil && ev.Meta.Name != "" {
						sessionName = ev.Meta.Name
					}
					if ev.Type == domain.EventRequestMetric && ev.RequestMetric != nil {
						rm := ev.RequestMetric
						ts := rm.CompletedAt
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
						row := domain.RequestMetricView{
							EstimatedDuration: rm.EstimatedDuration,
							EstimatedEnd:      rm.EstimatedEnd,
							UsageAt:           rm.UsageAt,
							InferredModel:     rm.InferredModel,
							InclusiveInput:    rm.InclusiveInput,
							AdapterKind:       "codex", SourceKind: domain.SourceCodex,
							ID:                  key,
							SessionID:           sid,
							SessionName:         sessionName,
							Source:              sourceName,
							Model:               rm.Model,
							TimestampMs:         ts.UnixMilli(),
							CompletedAt:         ts,
							TotalDurationMs:     rm.TotalDurationMs,
							TTFTMs:              rm.TTFTMs,
							TTFTApproximate:     rm.TTFTApproximate,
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
						if rm.Status == "error" || rm.Status == "rate_limited" {
							row.ErrorCategory = errcluster.Classify(errcluster.Input{IsError: true, Kind: "request", Status: rm.Status, HTTPCode: rm.HTTPCode, Summary: rm.ErrorSummary})
						}
						visit(row)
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
}
