package registry

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/domain"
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

// NewAdapter 根据 Agent 配置通过注册表单点构建实时适配器
func NewAdapter(spec domain.AgentSourceConfig) (domain.Adapter, string, error) {
	kind := strings.ToLower(strings.TrimSpace(spec.Kind))
	desc, ok := Get(kind)
	if !ok || !desc.Supported || desc.NewAdapter == nil {
		return nil, "", fmt.Errorf("不支持的 Agent 类型: %s", spec.Kind)
	}
	srcName := ResolveSourceName(spec)
	return desc.NewAdapter(spec.LogDir, srcName), srcName, nil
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
	return desc.ScanHistory(ctx, spec.LogDir, srcName, since, customPricing)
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
