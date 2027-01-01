package registry

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/domain"
	"github.com/ZhaoJun233/sidexis/internal/ingestion"
	"github.com/ZhaoJun233/sidexis/internal/ingestion/claude"
	"github.com/ZhaoJun233/sidexis/internal/ingestion/codex"
	"github.com/ZhaoJun233/sidexis/internal/ingestion/transcript"
)

// CandidateEnv 描述本机自动探测所需的只读环境路径与变量读取器
type CandidateEnv struct {
	HomeDir      string
	AppData      string
	LocalAppData string
	Getenv       func(string) string
}

// CandidateRoot 描述探测到的单个候选配置根目录及其命名与优先级
type CandidateRoot struct {
	Path          string
	SuggestedName string
	// Priority 越小优先级越高：0=环境变量显式指定，1=标准默认目录，2=多配置子目录
	Priority int
}

// AdapterFactory 创建指定 Agent 类型的实时只读日志适配器
type AdapterFactory func(rootDir, sourceName string) domain.Adapter

// HistoryScanner 只读扫描指定 Agent 类型的历史请求明细
type HistoryScanner func(
	ctx context.Context,
	rootDir string,
	sourceName string,
	since time.Time,
	customPricing []domain.ModelPricingRule,
) ([]domain.RequestMetricView, error)

// AgentDescriptor 以声明式元数据统一驱动本机探测、配置校验、实时适配与历史扫描
type AgentDescriptor struct {
	Kind           string
	DisplayName    string
	Supported      bool
	StorageFormat  string
	LogSubdir      string
	CLIBinaries    []string
	CandidateRoots func(env CandidateEnv) []CandidateRoot
	NewAdapter     AdapterFactory
	ScanHistory    HistoryScanner
	MatchLog       func(string) bool
}

func extension(kind, name, folder string) AgentDescriptor {
	return AgentDescriptor{Kind: kind, DisplayName: name, StorageFormat: "json", LogSubdir: "tasks",
		CandidateRoots: func(env CandidateEnv) []CandidateRoot {
			if env.AppData == "" {
				return nil
			}
			return []CandidateRoot{{Path: filepath.Join(env.AppData, "Code", "User", "globalStorage", folder), SuggestedName: name, Priority: 1}}
		},
	}
}

var descriptors = []AgentDescriptor{
	{Kind: "qwen", DisplayName: "Qwen Code", StorageFormat: "jsonl", LogSubdir: "projects", CLIBinaries: []string{"qwen"},
		CandidateRoots: func(env CandidateEnv) []CandidateRoot {
			return collectProfileRoots(env, "", ".qwen", "Qwen Code", "Qwen")
		},
	},
	{Kind: "gemini", DisplayName: "Gemini CLI", StorageFormat: "json/jsonl", LogSubdir: "tmp", CLIBinaries: []string{"gemini"},
		CandidateRoots: func(env CandidateEnv) []CandidateRoot {
			return collectProfileRoots(env, "", ".gemini", "Gemini CLI", "Gemini")
		},
	},
	extension("cline", "Cline", "saoudrizwan.claude-dev"),
	extension("roo", "Roo Code", "rooveterinaryinc.roo-cline"),
	extension("kilo", "Kilo Code", "kilocode.kilo-code"),
	{
		Kind:          "claude",
		DisplayName:   "Claude Code",
		Supported:     true,
		StorageFormat: "jsonl",
		LogSubdir:     "projects",
		CLIBinaries:   []string{"claude"},
		CandidateRoots: func(env CandidateEnv) []CandidateRoot {
			return collectProfileRoots(env, "CLAUDE_CONFIG_DIR", ".claude", "Claude Code", "Claude")
		},
		NewAdapter: func(rootDir, sourceName string) domain.Adapter {
			return claude.NewAdapter(claude.Options{
				RootDir:    rootDir,
				SourceName: sourceName,
			})
		},
		ScanHistory: claude.ScanHistoricalRequests,
	},
	{
		Kind:          "codex",
		DisplayName:   "Codex CLI",
		Supported:     true,
		StorageFormat: "jsonl",
		LogSubdir:     "sessions",
		CLIBinaries:   []string{"codex"},
		CandidateRoots: func(env CandidateEnv) []CandidateRoot {
			return collectProfileRoots(env, "CODEX_HOME", ".codex", "Codex CLI", "Codex")
		},
		NewAdapter: func(rootDir, sourceName string) domain.Adapter {
			return codex.NewAdapter(codex.Options{
				RootDir:    rootDir,
				SourceName: sourceName,
			})
		},
		ScanHistory: codex.ScanHistoricalRequests,
	},
	{
		Kind:          "pi",
		DisplayName:   "Pi Coding Agent",
		Supported:     false,
		StorageFormat: "jsonl",
		LogSubdir:     "sessions",
		CLIBinaries:   []string{"pi"},
		CandidateRoots: func(env CandidateEnv) []CandidateRoot {
			var out []CandidateRoot
			if env.HomeDir != "" {
				out = append(out,
					CandidateRoot{Path: filepath.Join(env.HomeDir, ".pi", "agent"), SuggestedName: "Pi Coding Agent", Priority: 1},
					CandidateRoot{Path: filepath.Join(env.HomeDir, ".pi"), SuggestedName: "Pi Coding Agent", Priority: 2},
				)
			}
			return out
		},
	},
	{
		Kind:          "qoder",
		DisplayName:   "Qoder",
		Supported:     false,
		StorageFormat: "mixed",
		LogSubdir:     "",
		CLIBinaries:   []string{"qoder", "qodercli"},
		CandidateRoots: func(env CandidateEnv) []CandidateRoot {
			var out []CandidateRoot
			if env.HomeDir != "" {
				out = append(out, CandidateRoot{Path: filepath.Join(env.HomeDir, ".qoder"), SuggestedName: "Qoder", Priority: 1})
			}
			if env.AppData != "" {
				out = append(out, CandidateRoot{Path: filepath.Join(env.AppData, "Qoder"), SuggestedName: "Qoder", Priority: 2})
			}
			return out
		},
	},
	{
		Kind:          "opencode",
		DisplayName:   "OpenCode",
		StorageFormat: "json",
		LogSubdir:     "storage/message",
		CLIBinaries:   []string{"opencode"},
		CandidateRoots: func(env CandidateEnv) []CandidateRoot {
			var out []CandidateRoot
			if env.HomeDir != "" {
				out = append(out,
					CandidateRoot{Path: filepath.Join(env.HomeDir, ".local", "share", "opencode"), SuggestedName: "OpenCode", Priority: 1},
					CandidateRoot{Path: filepath.Join(env.HomeDir, ".opencode"), SuggestedName: "OpenCode", Priority: 2},
				)
			}
			if env.AppData != "" {
				out = append(out, CandidateRoot{Path: filepath.Join(env.AppData, "opencode"), SuggestedName: "OpenCode", Priority: 2})
			}
			return out
		},
	},
	{
		Kind:          "cursor",
		DisplayName:   "Cursor",
		StorageFormat: "jsonl",
		LogSubdir:     "projects",
		CLIBinaries:   []string{"cursor"},
		CandidateRoots: func(env CandidateEnv) []CandidateRoot {
			var out []CandidateRoot
			if env.AppData != "" {
				out = append(out, CandidateRoot{Path: filepath.Join(env.AppData, "Cursor"), SuggestedName: "Cursor", Priority: 2})
			}
			if env.HomeDir != "" {
				out = append(out, CandidateRoot{Path: filepath.Join(env.HomeDir, ".cursor"), SuggestedName: "Cursor", Priority: 1})
			}
			return out
		},
	},
	{
		Kind:          "antigravity",
		DisplayName:   "Antigravity",
		StorageFormat: "jsonl",
		LogSubdir:     "brain",
		CLIBinaries:   []string{"antigravity"},
		CandidateRoots: func(env CandidateEnv) []CandidateRoot {
			var out []CandidateRoot
			if env.HomeDir != "" {
				out = append(out, CandidateRoot{Path: filepath.Join(env.HomeDir, ".gemini", "antigravity"), SuggestedName: "Antigravity", Priority: 1})
			}
			if env.AppData != "" {
				out = append(out, CandidateRoot{Path: filepath.Join(env.AppData, "Antigravity"), SuggestedName: "Antigravity", Priority: 2})
			}
			return out
		},
	},
	{
		Kind:          "copilot",
		DisplayName:   "GitHub Copilot CLI",
		Supported:     false,
		StorageFormat: "jsonl",
		LogSubdir:     "session-state",
		CLIBinaries:   []string{"copilot", "github-copilot-cli"},
		CandidateRoots: func(env CandidateEnv) []CandidateRoot {
			var out []CandidateRoot
			if env.HomeDir != "" {
				out = append(out, CandidateRoot{Path: filepath.Join(env.HomeDir, ".copilot"), SuggestedName: "GitHub Copilot CLI", Priority: 1})
			}
			if env.AppData != "" {
				out = append(out, CandidateRoot{Path: filepath.Join(env.AppData, "GitHub Copilot"), SuggestedName: "GitHub Copilot CLI", Priority: 2})
			}
			return out
		},
	},
	{
		Kind:          "orca",
		DisplayName:   "Orca",
		Supported:     false,
		StorageFormat: "sqlite",
		LogSubdir:     "",
		CLIBinaries:   []string{"orca"},
		CandidateRoots: func(env CandidateEnv) []CandidateRoot {
			var out []CandidateRoot
			if env.AppData != "" {
				out = append(out, CandidateRoot{Path: filepath.Join(env.AppData, "orca"), SuggestedName: "Orca", Priority: 1})
			}
			if env.HomeDir != "" {
				out = append(out, CandidateRoot{Path: filepath.Join(env.HomeDir, ".orca"), SuggestedName: "Orca", Priority: 2})
			}
			return out
		},
	},
}

var descriptorByKind = func() map[string]AgentDescriptor {
	m := make(map[string]AgentDescriptor, len(descriptors))
	for index, d := range descriptors {
		switch d.Kind {
		case "pi", "copilot", "gemini", "qwen", "cursor", "antigravity", "opencode", "cline", "roo", "kilo":
			d.Supported = true
			d.MatchLog = func(rel string) bool { return transcript.Match(d.Kind, rel) }
			adapter := func(root, source string) transcript.Adapter {
				return transcript.Adapter{Root: filepath.Join(root, d.LogSubdir), Kind: d.Kind, Source: source}
			}
			d.NewAdapter = func(root, source string) domain.Adapter { return adapter(root, source) }
			d.ScanHistory = func(ctx context.Context, root, source string, since time.Time, pricing []domain.ModelPricingRule) ([]domain.RequestMetricView, error) {
				return adapter(root, source).History(ctx, since, pricing)
			}
			descriptors[index] = d
		}
		m[d.Kind] = d
	}
	return m
}()

// All 返回按声明顺序排列的全部 Agent 描述符副本
func All() []AgentDescriptor {
	out := make([]AgentDescriptor, len(descriptors))
	copy(out, descriptors)
	return out
}

// Get 按类型标识查询 Agent 描述符（忽略大小写与首尾空白）
func Get(kind string) (AgentDescriptor, bool) {
	d, ok := descriptorByKind[strings.ToLower(strings.TrimSpace(kind))]
	return d, ok
}

// IsSupportedKind 返回该 Agent 类型在本期是否已实现实时与历史解析
func IsSupportedKind(kind string) bool {
	d, ok := Get(kind)
	return ok && d.Supported
}

// ResolveSourceName 将配置的 Agent 映射为 Hub 与查询服务统一使用的分组来源名
func ResolveSourceName(spec domain.AgentSourceConfig) string {
	if spec.ID == "claude-default" && strings.EqualFold(strings.TrimSpace(spec.Name), "Claude Code") {
		return "claude"
	}
	if name := strings.TrimSpace(spec.Name); name != "" {
		return name
	}
	if kind := strings.ToLower(strings.TrimSpace(spec.Kind)); kind != "" {
		return kind
	}
	return spec.ID
}

// 每次创建监听实例都获得新的进程内编号，原生日志不能指定此编号。
var nextInstance atomic.Uint64

type LiveAdapter interface {
	domain.Adapter
	InstanceID() uint64
}

// NewAdapter 根据 Agent 配置通过注册表单点构建实时适配器
func NewAdapter(spec domain.AgentSourceConfig) (LiveAdapter, string, error) {
	kind := strings.ToLower(strings.TrimSpace(spec.Kind))
	desc, ok := Get(kind)
	if !ok || !desc.Supported || desc.NewAdapter == nil {
		return nil, "", fmt.Errorf("不支持的 Agent 类型: %s", spec.Kind)
	}
	srcName := ResolveSourceName(spec)
	return identifiedAdapter{desc.NewAdapter(spec.LogDir, srcName), kind, spec.ID, nextInstance.Add(1)}, srcName, nil
}

type identifiedAdapter struct {
	domain.Adapter
	kind, id string
	instance uint64
}

func (a identifiedAdapter) InstanceID() uint64 { return a.instance }

func (a identifiedAdapter) Start(ctx context.Context, out chan<- domain.SessionEvent) error {
	events := make(chan domain.SessionEvent)
	done := make(chan error, 1)
	go func() { done <- a.Adapter.Start(ctx, events) }()
	for {
		select {
		case err := <-done:
			return err
		case ev := <-events:
			ev.SetAdapterIdentity(a.kind, a.id)
			ev.SourceInstanceID = a.instance
			select {
			case out <- ev:
			case <-ctx.Done():
				return <-done
			}
		}
	}
}

// ScanHistory 根据 Agent 配置通过注册表单点扫描指定时间窗口内的历史请求明细
func ScanHistory(
	ctx context.Context,
	spec domain.AgentSourceConfig,
	since time.Time,
	customPricing []domain.ModelPricingRule,
) ([]domain.RequestMetricView, error) {
	kind := strings.ToLower(strings.TrimSpace(spec.Kind))
	desc, ok := Get(kind)
	if !ok || !desc.Supported || desc.ScanHistory == nil {
		return nil, nil
	}
	srcName := ResolveSourceName(spec)
	items, err := desc.ScanHistory(ctx, spec.LogDir, srcName, since, customPricing)
	for i := range items {
		stamp(&items[i], kind, spec.ID)
	}
	return items, err
}

func stamp(row *domain.RequestMetricView, kind, id string) {
	row.AdapterKind, row.SourceID, row.IsMock = kind, id, false
	row.SourceKind = domain.SourceKindForAdapter(kind)
}

var ErrHistoryLimit = errors.New("历史扫描达到上限")

// HistoryBudget is shared across all enabled sources of a single scan.
type HistoryBudget struct{ Files, Records int }

func (scan *HistoryScan) WalkHistory(ctx context.Context, spec domain.AgentSourceConfig, since time.Time, pricing []domain.ModelPricingRule, budget *HistoryBudget, visit func(domain.RequestMetricView, int) error) error {
	desc, ok := Get(spec.Kind)
	if !ok || !desc.Supported || spec.LogDir == "" {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	root := filepath.Join(spec.LogDir, desc.LogSubdir)
	dir, err := ingestion.OpenHistoryDirectory(spec.LogDir, desc.LogSubdir)
	if errors.Is(err, os.ErrNotExist) {
		scan.missing = append(scan.missing, spec)
		return nil
	}
	if err != nil {
		return err
	}
	scan.roots.Observe(spec)
	source := ResolveSourceName(spec)
	isTranscript := desc.MatchLog != nil
	// 只并发打开同一轮中已入选的日志；解析、额度扣减和回调仍按枚举顺序执行。
	var pending []historyFile
	flush := func() error {
		defer func() { pending = nil }()
		return readHistoryBatch(ctx, pending, func(item historyFile) error {
			if isTranscript {
				var snapshot bytes.Buffer
				if err := readTranscriptSnapshot(ctx, item.file, budget, &snapshot); err != nil {
					return err
				}
				adapter := transcript.Adapter{Root: root, Kind: desc.Kind, Source: source}
				return adapter.VisitSnapshot(ctx, item.file.Name(), snapshot.Bytes(), item.modified, since, pricing, func(row domain.RequestMetricView) error {
					row.SourceRoot = spec.LogDir
					stamp(&row, desc.Kind, spec.ID)
					return visit(row, 0)
				})
			}
			return scan.scanMetrics(ctx, item.file, dir, item.rel, spec, source, desc.Kind, item.lineCtx, item.modified, since, pricing, budget, visit)
		})
	}
	err = dir.Walk(ctx, func(rel string, d fs.DirEntry, open func() (*os.File, error)) error {
		if d.IsDir() {
			if strings.EqualFold(d.Name(), "transcripts") {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || isTranscript && !desc.MatchLog(filepath.ToSlash(rel)) || !isTranscript && !strings.EqualFold(filepath.Ext(rel), ".jsonl") {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		if desc.Kind != "codex" && fi.ModTime().Before(since) {
			return nil
		}
		path := filepath.Join(root, rel)
		var lineCtx claude.LineContext
		if desc.Kind == "claude" {
			var match bool
			lineCtx, match = claude.HistoricalContext("projects/"+filepath.ToSlash(rel), path, fi.ModTime())
			if !match {
				return nil
			}
			if lineCtx.SubagentID != "" {
				main, err := dir.Open(filepath.Dir(filepath.Dir(rel)) + ".jsonl")
				if errors.Is(err, os.ErrNotExist) {
					return nil
				}
				if err != nil {
					return err
				}
				if err := main.Close(); err != nil {
					return err
				}
			}
		}
		if budget.Files <= 0 {
			return ErrHistoryLimit
		}
		budget.Files--
		pending = append(pending, historyFile{rel: rel, modified: fi.ModTime(), lineCtx: lineCtx, open: open})
		if len(pending) == 12 || budget.Files == 0 || desc.Kind != "codex" {
			return flush()
		}
		return nil
	}, flush)
	if err == nil && ctx.Err() == nil {
		err = dir.Verify()
	}
	if err == nil {
		err = ctx.Err()
	}
	if closeErr := dir.Close(); closeErr != nil {
		return errors.Join(err, closeErr)
	}
	return err
}

type historyFile struct {
	rel      string
	modified time.Time
	lineCtx  claude.LineContext
	open     func() (*os.File, error)
	file     *os.File
	err      error
}

func readHistoryBatch(ctx context.Context, batch []historyFile, consume func(historyFile) error) error {
	var wg sync.WaitGroup
	for i := range batch {
		open := func() {
			if ctx.Err() == nil {
				batch[i].file, batch[i].err = batch[i].open()
			}
		}
		if len(batch) == 1 {
			open()
		} else {
			wg.Go(open)
		}
	}
	wg.Wait()
	var err error
	for _, item := range batch {
		if err == nil {
			err = ctx.Err()
		}
		if err == nil {
			err = item.err
		}
		if err == nil {
			err = consume(item)
		}
		if item.file != nil {
			if closeErr := item.file.Close(); closeErr != nil {
				err = errors.Join(err, closeErr)
			}
		}
	}
	return err
}

func (scan *HistoryScan) scanMetrics(ctx context.Context, file *os.File, dir *ingestion.HistoryDirectory, rel string, spec domain.AgentSourceConfig, source, kind string, lineCtx claude.LineContext, modified, since time.Time, pricing []domain.ModelPricingRule, budget *HistoryBudget, visit func(domain.RequestMetricView, int) error) error {
	path := file.Name()
	sid := strings.TrimPrefix(strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)), "rollout-")
	name, subName := sid, lineCtx.SubagentID
	if kind == "claude" {
		sid = lineCtx.SessionID
		name = filepath.Base(filepath.Dir(path))
		if subName != "" {
			name = filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(path))))
			meta, err := dir.Open(strings.TrimSuffix(rel, ".jsonl") + ".meta.json")
			if err == nil {
				defer meta.Close()
				if budget.Files <= 0 {
					return ErrHistoryLimit
				}
				budget.Files--
				data, err := io.ReadAll(meta)
				if err != nil {
					return err
				}
				if ev, err := claude.ParseSubagentMeta(data, sid, subName, modified); err == nil && ev.Subagent != nil && ev.Subagent.Name != "" {
					subName = ev.Subagent.Name
				}
			} else if !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	corr, tracker := claude.NewRequestCorrelator(), codex.NewRolloutTracker()
	reader := bufio.NewReaderSize(file, 64<<10)
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		line, readErr := readHistoryLine(ctx, reader)
		if readErr != nil && readErr != io.EOF {
			return readErr
		}
		if len(line) > 0 {
			line = bytes.TrimPrefix(line, []byte{0xef, 0xbb, 0xbf})
			var events []domain.SessionEvent
			if kind == "claude" {
				events = claude.ParseTranscriptLineWithCorrelator(line, lineCtx, corr)
			} else {
				var detected string
				events, detected = codex.ParseRolloutLineWithTracker(line, source, sid, path, modified, tracker)
				if detected != "" {
					sid = detected
				}
			}
			for _, ev := range events {
				if kind == "codex" {
					scan.Turns.Observe(spec.ID, ev)
				}
				if ev.Meta != nil && ev.Meta.Name != "" && lineCtx.SubagentID == "" {
					name = ev.Meta.Name
				}
				m := ev.RequestMetric
				if m == nil {
					continue
				}
				if budget.Records <= 0 {
					return ErrHistoryLimit
				}
				budget.Records--
				completed := m.CompletedAt
				if completed.IsZero() {
					completed = ev.Timestamp
				}
				if !m.InclusiveInput && completed.Before(since) {
					continue
				}
				row := domain.RequestMetricView{
					EstimatedDuration: m.EstimatedDuration,
					EstimatedEnd:      m.EstimatedEnd,
					UsageAt:           m.UsageAt,
					InferredModel:     m.InferredModel,
					InclusiveInput:    m.InclusiveInput,
					SourceRoot:        spec.LogDir, CompletedAt: completed,
					ID: m.RequestID, SessionID: sid, SessionName: name, Source: source,
					SubagentID: lineCtx.SubagentID, SubagentName: subName, IsSubagent: m.IsSubagent || lineCtx.SubagentID != "",
					Model: m.Model, TimestampMs: completed.UnixMilli(), TotalDurationMs: m.TotalDurationMs,
					TTFTMs: m.TTFTMs, TTFTApproximate: m.TTFTApproximate, ThinkingMs: m.ThinkingMs, ToolStreamMs: m.ToolStreamMs,
					InputTokens: m.InputTokens, OutputTokens: m.OutputTokens, CacheCreationTokens: m.CacheCreationTokens, CacheReadTokens: m.CacheReadTokens,
					Status: m.Status, ErrorSummary: m.ErrorSummary,
				}
				stamp(&row, kind, spec.ID)
				row.CostUSD, row.HasCost = domain.EstimateCostUSDWithRules(m.Model, pricing, m.InputTokens, m.CacheCreationTokens, m.CacheReadTokens, m.OutputTokens)
				row.TokensPerSec, row.TokensPerSecApprox = domain.CalculateTokensPerSec(m.OutputTokens, m.TotalDurationMs, m.TTFTMs, m.TTFTApproximate)
				if err := visit(row, m.HTTPCode); err != nil {
					return err
				}
			}
		}
		if readErr == io.EOF {
			return nil
		}
	}
}

func readHistoryLine(ctx context.Context, reader *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		part, err := reader.ReadSlice('\n')
		if len(line)+len(part) > 16<<20 {
			return nil, ErrHistoryLimit
		}
		if line == nil && err != bufio.ErrBufferFull {
			return part, err
		}
		line = append(line, part...)
		if err != bufio.ErrBufferFull {
			return line, err
		}
	}
}

// 在同一文件句柄上计量和读取，超限时不交给解析器。
func readTranscriptSnapshot(ctx context.Context, file *os.File, budget *HistoryBudget, snapshot *bytes.Buffer) error {
	jsonl := strings.EqualFold(filepath.Ext(file.Name()), ".jsonl")
	buf := make([]byte, 64<<10)
	var size int64
	var last byte
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		n, err := file.Read(buf)
		if n > 0 {
			size += int64(n)
			last = buf[n-1]
			if jsonl {
				budget.Records -= bytes.Count(buf[:n], []byte{'\n'})
			} else {
				budget.Records -= bytes.Count(buf[:n], []byte{'{'})
			}
			if size > 64<<20 || budget.Records < 0 {
				return ErrHistoryLimit
			}
			snapshot.Write(buf[:n])
		}
		if err == io.EOF {
			if jsonl && size > 0 && last != '\n' {
				budget.Records--
			}
			if budget.Records < 0 {
				return ErrHistoryLimit
			}
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// collectProfileRoots 统一收集“环境变量显式指定 > 默认主目录 > 多配置子目录（prefix-*）”候选根路径
func collectProfileRoots(env CandidateEnv, envVar, defaultDirName, defaultDisplayName, shortPrefix string) []CandidateRoot {
	var out []CandidateRoot

	if env.Getenv != nil && envVar != "" {
		if val := strings.TrimSpace(env.Getenv(envVar)); val != "" {
			cleaned := filepath.Clean(val)
			name := defaultDisplayName
			base := filepath.Base(cleaned)
			if !strings.EqualFold(base, defaultDirName) {
				suffix := strings.TrimPrefix(strings.TrimPrefix(base, defaultDirName), "-")
				suffix = strings.TrimSpace(suffix)
				if suffix != "" {
					name = fmt.Sprintf("%s (%s)", shortPrefix, suffix)
				}
			}
			out = append(out, CandidateRoot{
				Path:          cleaned,
				SuggestedName: name,
				Priority:      0,
			})
		}
	}

	if env.HomeDir == "" {
		return out
	}

	out = append(out, CandidateRoot{
		Path:          filepath.Join(env.HomeDir, defaultDirName),
		SuggestedName: defaultDisplayName,
		Priority:      1,
	})

	entries, err := os.ReadDir(env.HomeDir)
	if err != nil {
		return out
	}

	prefixLower := strings.ToLower(defaultDirName) + "-"
	var subNames []string
	for _, entry := range entries {
		name := entry.Name()
		lower := strings.ToLower(name)
		if !strings.HasPrefix(lower, prefixLower) {
			continue
		}
		suffix := name[len(prefixLower):]
		if suffix == "" || isJunkProfileSuffix(suffix) {
			continue
		}
		fullPath := filepath.Join(env.HomeDir, name)
		// 兼容目录与指向目录的符号链接/Junction
		if fi, statErr := os.Stat(fullPath); statErr != nil || !fi.IsDir() {
			continue
		}
		subNames = append(subNames, name)
	}
	sort.Strings(subNames)

	for _, name := range subNames {
		suffix := name[len(prefixLower):]
		out = append(out, CandidateRoot{
			Path:          filepath.Join(env.HomeDir, name),
			SuggestedName: fmt.Sprintf("%s (%s)", shortPrefix, suffix),
			Priority:      2,
		})
	}
	return out
}

// isJunkProfileSuffix 过滤明显属于备份、临时文件或缓存垃圾的衍生目录名
func isJunkProfileSuffix(suffix string) bool {
	lower := strings.ToLower(strings.TrimSpace(suffix))
	if lower == "" {
		return true
	}
	junkTokens := []string{
		"backup", "bak", "old", "tmp", "temp", "cache", "trash", "archive", "orig", "copy",
	}
	// 按常见分隔符拆分后精确匹配垃圾词，避免误伤正常配置名
	parts := strings.FieldsFunc(lower, func(r rune) bool {
		return r == '-' || r == '_' || r == '.' || r == ' '
	})
	for _, part := range parts {
		for _, junk := range junkTokens {
			if part == junk {
				return true
			}
		}
	}
	return false
}
