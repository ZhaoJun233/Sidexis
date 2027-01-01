package registry

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"

	"github.com/ZhaoJun233/sidexis/internal/domain"
	"github.com/ZhaoJun233/sidexis/internal/ingestion/codex"
)

// 仅内置的初始 Claude 来源允许尚未安装。用户确认导入的来源均有独立 ID。
func isBuiltinSource(spec domain.AgentSourceConfig) bool {
	if spec.ID != "claude-default" || spec.Kind != "claude" {
		return false
	}
	home, err := os.UserHomeDir()
	return err == nil && home != "" && filepath.Clean(spec.LogDir) == filepath.Join(home, ".claude")
}

// HistoryRoots 共享磁盘和实时接入证据；状态变化使旧观测缓存失效。
type HistoryRoots struct {
	seen              sync.Map
	revision          atomic.Uint64
	OnBuiltinObserved func()
}

func (roots *HistoryRoots) Revision() uint64 { return roots.revision.Load() }

func (roots *HistoryRoots) Observe(spec domain.AgentSourceConfig) {
	desc, ok := Get(spec.Kind)
	if !ok || !desc.Supported || spec.LogDir == "" {
		return
	}
	path := filepath.Join(spec.LogDir, desc.LogSubdir)
	if _, loaded := roots.seen.LoadOrStore(path, struct{}{}); !loaded {
		roots.revision.Add(1)
	}
	if roots.OnBuiltinObserved != nil && isBuiltinSource(spec) {
		roots.OnBuiltinObserved()
	}
}

// HistoryScan 在合并实时数据后才能将缺失候选判为未初始化或失联。
type HistoryScan struct {
	Turns       codex.HistoryTurns
	roots       *HistoryRoots
	builtinSeen bool
	missing     []domain.AgentSourceConfig
}

func (roots *HistoryRoots) Begin(builtinSeen bool) *HistoryScan {
	return &HistoryScan{roots: roots, builtinSeen: builtinSeen, Turns: make(codex.HistoryTurns)}
}

func (scan *HistoryScan) Complete() (uint64, error) {
	revision := scan.roots.Revision()
	for _, spec := range scan.missing {
		desc, _ := Get(spec.Kind)
		_, known := scan.roots.seen.Load(filepath.Join(spec.LogDir, desc.LogSubdir))
		if known || scan.builtinSeen || !isBuiltinSource(spec) {
			return 0, errors.New("已接入的历史目录暂不可用")
		}
	}
	return revision, nil
}
