package discovery

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/ZhaoJun233/sidexis/internal/domain"
	"github.com/ZhaoJun233/sidexis/internal/ingestion"
	"github.com/ZhaoJun233/sidexis/internal/ingestion/registry"
)

const (
	defaultMaxProbeFiles = 2000
	defaultMaxProbeDepth = 6
)

// ScanOptions 配置本机只读自动探测器的环境依赖与安全枚举上限
type ScanOptions struct {
	HomeDir      string
	AppData      string
	LocalAppData string
	Getenv       func(string) string
	LookPath     func(string) (string, error)
	MaxFiles     int
	MaxDepth     int
}

type resolvedCandidate struct {
	desc          registry.AgentDescriptor
	detectedPath  string
	realRootPath  string
	realLogPath   string
	isSymlink     bool
	suggestedName string
	priority      int
}

type configuredMatch struct {
	agent domain.AgentSourceConfig
}

// ScanLocalAgents 执行纯只读本机 Agent 自动探测：双层物理路径去重 + 五态差异对比 + 轻量文件探针
func ScanLocalAgents(ctx context.Context, configured []domain.AgentSourceConfig, opts ScanOptions) []domain.DiscoveredAgentView {
	env := normalizeEnv(opts)
	lookPath := opts.LookPath
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	maxFiles := opts.MaxFiles
	if maxFiles <= 0 {
		maxFiles = defaultMaxProbeFiles
	}
	maxDepth := opts.MaxDepth
	if maxDepth <= 0 {
		maxDepth = defaultMaxProbeDepth
	}

	// 1. 构建已配置 Agent 的规范物理路径索引（按 kind + realLogPath，兼容符号链接与 Junction）
	configuredByPool := make(map[string]configuredMatch, len(configured))
	configuredByRoot := make(map[string]configuredMatch, len(configured))
	for _, ag := range configured {
		kind := strings.ToLower(strings.TrimSpace(ag.Kind))
		logDir := strings.TrimSpace(ag.LogDir)
		if kind == "" || logDir == "" {
			continue
		}
		desc, ok := registry.Get(kind)
		logSubdir := ""
		if ok {
			logSubdir = desc.LogSubdir
		}
		realRoot, realLog, _ := resolveTwoLayerPaths(logDir, logSubdir)
		poolKey := kind + "|" + canonicalPathKey(realLog)
		rootKey := kind + "|" + canonicalPathKey(realRoot)

		// 若同一池已有配置，优先保留已启用条目
		if prev, exists := configuredByPool[poolKey]; !exists || (!prev.agent.Enabled && ag.Enabled) {
			configuredByPool[poolKey] = configuredMatch{agent: ag}
		}
		if prev, exists := configuredByRoot[rootKey]; !exists || (!prev.agent.Enabled && ag.Enabled) {
			configuredByRoot[rootKey] = configuredMatch{agent: ag}
		}
	}

	// 2. 枚举注册表中全部 Agent 的本机候选目录（只读 os.Stat / os.ReadDir）
	cliCache := make(map[string]bool)
	checkCLI := func(desc registry.AgentDescriptor) bool {
		if v, ok := cliCache[desc.Kind]; ok {
			return v
		}
		installed := false
		for _, bin := range desc.CLIBinaries {
			if _, err := lookPath(bin); err == nil {
				installed = true
				break
			}
		}
		cliCache[desc.Kind] = installed
		return installed
	}

	var candidates []resolvedCandidate
	seenDetected := make(map[string]struct{})

	for _, desc := range registry.All() {
		if ctx.Err() != nil {
			return nil
		}
		if desc.CandidateRoots == nil {
			continue
		}
		roots := desc.CandidateRoots(env)
		// 按优先级排序，确保同一目录被环境变量与默认路径同时命中时保留更高优先级
		sort.SliceStable(roots, func(i, j int) bool {
			return roots[i].Priority < roots[j].Priority
		})
		for _, r := range roots {
			if ctx.Err() != nil {
				return nil
			}
			cleanPath := filepath.Clean(strings.TrimSpace(r.Path))
			if cleanPath == "" || cleanPath == "." {
				continue
			}
			detKey := desc.Kind + "|" + canonicalPathKey(cleanPath)
			if _, dup := seenDetected[detKey]; dup {
				continue
			}
			fi, err := os.Stat(cleanPath)
			if err != nil || !fi.IsDir() {
				continue
			}
			seenDetected[detKey] = struct{}{}

			realRoot, realLog, isSym := resolveTwoLayerPaths(cleanPath, desc.LogSubdir)
			candidates = append(candidates, resolvedCandidate{
				desc:          desc,
				detectedPath:  cleanPath,
				realRootPath:  realRoot,
				realLogPath:   realLog,
				isSymlink:     isSym,
				suggestedName: r.SuggestedName,
				priority:      r.Priority,
			})
		}
	}

	// 3. 按 (Kind, RealLogPath) 分组去重：同池多目录优先保留规范主目录，其余标为 shared_log_pool
	poolGroups := make(map[string][]resolvedCandidate)
	var poolKeys []string
	for _, c := range candidates {
		pk := c.desc.Kind + "|" + canonicalPathKey(c.realLogPath)
		if _, exists := poolGroups[pk]; !exists {
			poolKeys = append(poolKeys, pk)
		}
		poolGroups[pk] = append(poolGroups[pk], c)
	}

	views := make([]domain.DiscoveredAgentView, 0, len(candidates))
	for _, pk := range poolKeys {
		if ctx.Err() != nil {
			return nil
		}
		group := poolGroups[pk]
		sort.SliceStable(group, func(i, j int) bool {
			if group[i].priority != group[j].priority {
				return group[i].priority < group[j].priority
			}
			if len(group[i].detectedPath) != len(group[j].detectedPath) {
				return len(group[i].detectedPath) < len(group[j].detectedPath)
			}
			return strings.ToLower(group[i].detectedPath) < strings.ToLower(group[j].detectedPath)
		})

		primary := group[0]
		cliInstalled := checkCLI(primary.desc)
		fileCount, lastActiveMs := probeLogDir(ctx, primary.realLogPath, primary.desc, maxFiles, maxDepth)
		if ctx.Err() != nil {
			return nil
		}

		primaryStatus := domain.DiscoveryAvailable
		matchedID := ""
		matchedName := ""
		if !primary.desc.Supported || (primary.desc.MatchLog != nil && fileCount == 0 && configuredByPool[pk].agent.ID == "") {
			primaryStatus = domain.DiscoveryUnsupported
		} else {
			match, ok := configuredByPool[pk]
			if !ok {
				rootKey := primary.desc.Kind + "|" + canonicalPathKey(primary.realRootPath)
				match, ok = configuredByRoot[rootKey]
			}
			if ok {
				matchedID = match.agent.ID
				matchedName = match.agent.Name
				if match.agent.Enabled {
					primaryStatus = domain.DiscoveryConfigured
				} else {
					primaryStatus = domain.DiscoveryConfiguredDisabled
				}
			}
		}

		primaryLabel := primary.suggestedName
		if matchedName != "" {
			primaryLabel = matchedName
		} else if primaryLabel == "" {
			primaryLabel = filepath.Base(primary.detectedPath)
		}

		views = append(views, domain.DiscoveredAgentView{
			CandidateID:      buildCandidateID(primary.desc.Kind, primary.detectedPath),
			Kind:             primary.desc.Kind,
			DisplayName:      primary.desc.DisplayName,
			SuggestedName:    primary.suggestedName,
			Supported:        primaryStatus != domain.DiscoveryUnsupported,
			StorageFormat:    primary.desc.StorageFormat,
			DetectedPath:     primary.detectedPath,
			RealLogPath:      primary.realLogPath,
			IsSymlink:        primary.isSymlink,
			CLIInstalled:     cliInstalled,
			SessionFileCount: fileCount,
			LastActiveMs:     lastActiveMs,
			Status:           primaryStatus,
			MatchedAgentID:   matchedID,
			MatchedAgentName: matchedName,
		})

		for _, dup := range group[1:] {
			views = append(views, domain.DiscoveredAgentView{
				CandidateID:      buildCandidateID(dup.desc.Kind, dup.detectedPath),
				Kind:             dup.desc.Kind,
				DisplayName:      dup.desc.DisplayName,
				SuggestedName:    dup.suggestedName,
				Supported:        primaryStatus != domain.DiscoveryUnsupported,
				StorageFormat:    dup.desc.StorageFormat,
				DetectedPath:     dup.detectedPath,
				RealLogPath:      dup.realLogPath,
				IsSymlink:        dup.isSymlink,
				CLIInstalled:     cliInstalled,
				SessionFileCount: fileCount,
				LastActiveMs:     lastActiveMs,
				Status:           domain.DiscoverySharedLogPool,
				MatchedAgentID:   matchedID,
				MatchedAgentName: matchedName,
				SharedWithLabel:  primaryLabel,
			})
		}
	}

	// 4. 确定性排序：可导入 > 已配置未启用 > 已配置 > 共享日志池 > 暂未适配
	sort.SliceStable(views, func(i, j int) bool {
		ri, rj := statusSortRank(views[i].Status), statusSortRank(views[j].Status)
		if ri != rj {
			return ri < rj
		}
		if views[i].Kind != views[j].Kind {
			return views[i].Kind < views[j].Kind
		}
		if views[i].LastActiveMs != views[j].LastActiveMs {
			return views[i].LastActiveMs > views[j].LastActiveMs
		}
		return strings.ToLower(views[i].DetectedPath) < strings.ToLower(views[j].DetectedPath)
	})

	return views
}

// ResolveTwoLayerPaths 对外暴露双层物理路径解析，供上层按需复用
func ResolveTwoLayerPaths(rootDir, logSubdir string) (realRoot, realLog string, isSymlink bool) {
	return resolveTwoLayerPaths(rootDir, logSubdir)
}

func resolveTwoLayerPaths(rootDir, logSubdir string) (realRoot, realLog string, isSymlink bool) {
	cleanRoot := filepath.Clean(rootDir)
	realRoot = cleanRoot
	if resolved, err := ingestion.ResolveRealPath(cleanRoot); err == nil && resolved != "" {
		realRoot = filepath.Clean(resolved)
	}
	if canonicalPathKey(realRoot) != canonicalPathKey(cleanRoot) || isReparseOrSymlink(cleanRoot) {
		isSymlink = true
	}

	if logSubdir == "" {
		return realRoot, realRoot, isSymlink
	}

	// 优先解析 <root>/<LogSubdir>（兼容根未链接但子目录单独做 Junction 的多配置池）
	directLog := filepath.Join(cleanRoot, logSubdir)
	if _, err := os.Stat(directLog); err == nil {
		if resolved, rErr := ingestion.ResolveRealPath(directLog); rErr == nil && resolved != "" {
			realLog = filepath.Clean(resolved)
		} else {
			realLog = filepath.Clean(directLog)
		}
		if canonicalPathKey(realLog) != canonicalPathKey(directLog) || isReparseOrSymlink(directLog) {
			isSymlink = true
		}
		return realRoot, realLog, isSymlink
	}

	// 回退解析 <RealRoot>/<LogSubdir>
	fallbackLog := filepath.Join(realRoot, logSubdir)
	if resolved, rErr := ingestion.ResolveRealPath(fallbackLog); rErr == nil && resolved != "" {
		realLog = filepath.Clean(resolved)
	} else {
		realLog = filepath.Clean(fallbackLog)
	}
	return realRoot, realLog, isSymlink
}

func isReparseOrSymlink(path string) bool {
	fi, err := os.Lstat(path)
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeSymlink != 0
}

// probeLogDir 轻量只读探针：统计会话文件数与最近活跃时间，受深度与文件数上限保护，严格跳过 transcripts/
func probeLogDir(ctx context.Context, dir string, desc registry.AgentDescriptor, maxFiles, maxDepth int) (fileCount int, lastActiveMs int64) {
	if dir == "" {
		return 0, 0
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return 0, 0
	}

	visited := 0
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, walkErr error) error {
		if ctx.Err() != nil {
			return fs.SkipAll
		}
		if walkErr != nil {
			return nil
		}
		if visited >= maxFiles {
			return fs.SkipAll
		}
		rel, relErr := filepath.Rel(dir, path)
		if relErr != nil {
			return nil
		}
		if rel == "." {
			return nil
		}
		depth := strings.Count(filepath.ToSlash(rel), "/") + 1
		if d.IsDir() {
			nameLower := strings.ToLower(d.Name())
			// 严格跳过冷归档 transcripts 与子 Agent 目录
			if nameLower == "transcripts" || nameLower == "subagents" || nameLower == "node_modules" || nameLower == ".git" {
				return filepath.SkipDir
			}
			if depth >= maxDepth {
				return filepath.SkipDir
			}
			return nil
		}

		visited++
		lowerName := strings.ToLower(d.Name())
		if desc.MatchLog != nil {
			if !desc.MatchLog(rel) {
				return nil
			}
			fileCount++
		} else if desc.StorageFormat == "jsonl" {
			if !strings.HasSuffix(lowerName, ".jsonl") {
				return nil
			}
			fileCount++
		}
		if fi, fiErr := d.Info(); fiErr == nil {
			ms := fi.ModTime().UnixMilli()
			if ms > lastActiveMs {
				lastActiveMs = ms
			}
		}
		return nil
	})
	return fileCount, lastActiveMs
}

func normalizeEnv(opts ScanOptions) registry.CandidateEnv {
	getenv := opts.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	home := strings.TrimSpace(opts.HomeDir)
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	appData := strings.TrimSpace(opts.AppData)
	if appData == "" {
		appData = strings.TrimSpace(getenv("APPDATA"))
	}
	localAppData := strings.TrimSpace(opts.LocalAppData)
	if localAppData == "" {
		localAppData = strings.TrimSpace(getenv("LOCALAPPDATA"))
	}
	return registry.CandidateEnv{
		HomeDir:      home,
		AppData:      appData,
		LocalAppData: localAppData,
		Getenv:       getenv,
	}
}

func canonicalPathKey(p string) string {
	return strings.ToLower(filepath.Clean(strings.TrimSpace(p)))
}

func buildCandidateID(kind, detectedPath string) string {
	sum := sha256.Sum256([]byte(kind + "|" + canonicalPathKey(detectedPath)))
	return kind + "-" + hex.EncodeToString(sum[:6])
}

func statusSortRank(status domain.AgentDiscoveryStatus) int {
	switch status {
	case domain.DiscoveryAvailable:
		return 0
	case domain.DiscoveryConfiguredDisabled:
		return 1
	case domain.DiscoveryConfigured:
		return 2
	case domain.DiscoverySharedLogPool:
		return 3
	case domain.DiscoveryUnsupported:
		return 4
	default:
		return 5
	}
}
