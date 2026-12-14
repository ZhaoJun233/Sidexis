package main

import (
	"context"

	"github.com/ZhaoJun233/sidexis/internal/domain"
	"github.com/ZhaoJun233/sidexis/internal/rules"
)

// RefreshAgentRules 手动重新执行本地常见 Agent 规则文件纯只读探测并刷新快照（隐私模式下返回脱敏副本）
func (a *App) RefreshAgentRules() domain.AgentRulesView {
	a.mu.Lock()
	h := a.hub
	ctx := a.runCtx
	opts := a.rulesOpts
	privacy := a.cfg.PrivacyMode
	a.mu.Unlock()

	projectPath := ""
	if h != nil && ctx != nil && ctx.Err() == nil {
		projectPath = h.ActiveProjectPath(ctx)
	}
	view := rules.Detect(projectPath, opts)
	if h != nil && ctx != nil && ctx.Err() == nil {
		h.SetRules(ctx, view)
	}
	a.mu.Lock()
	privacy = privacy || a.cfg.PrivacyMode
	a.mu.Unlock()
	if privacy {
		return domain.RedactRules(view)
	}
	return view
}

// runRulesLoop 后台只读感知常见 Agent 规则文件，启动时检测一次，随后响应活跃会话项目目录变化
func (a *App) runRulesLoop(ctx context.Context, projectCh <-chan string) {
	detectAndPublish := func(projectPath string) {
		if ctx.Err() != nil {
			return
		}
		a.mu.Lock()
		h := a.hub
		opts := a.rulesOpts
		a.mu.Unlock()
		view := rules.Detect(projectPath, opts)
		if h != nil && ctx.Err() == nil {
			h.SetRules(ctx, view)
		}
	}

	initialPath := ""
	a.mu.Lock()
	h := a.hub
	a.mu.Unlock()
	if h != nil && ctx.Err() == nil {
		initialPath = h.ActiveProjectPath(ctx)
	}
	detectAndPublish(initialPath)

	for {
		select {
		case <-ctx.Done():
			return
		case nextPath := <-projectCh:
			detectAndPublish(nextPath)
		}
	}
}
