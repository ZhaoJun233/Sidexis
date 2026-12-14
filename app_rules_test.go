package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/config"
	"github.com/ZhaoJun233/sidexis/internal/domain"
	"github.com/ZhaoJun233/sidexis/internal/rules"
)

func TestAppAgentRulesDetectionAndPrivacyRedaction(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "Users", "LocalUser")
	workspace := filepath.Join(tmp, "demo-project")

	writeFile := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(filepath.Join(home, ".claude", "CLAUDE.md"), "# Global Claude Rules\n")
	writeFile(filepath.Join(workspace, "AGENTS.md"), "# Project Rules\n")

	app := NewApp(false, "")
	app.disableNative = true
	app.cfgPath = filepath.Join(tmp, "config.json")
	app.rulesOpts = rules.DetectOptions{HomeDir: home}
	app.driver = &fakeWindowDriver{}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	app.startup(ctx)
	defer app.shutdown(ctx)

	app.hub.Events() <- domain.SessionEvent{
		ID:        "ev-rules-1",
		Source:    "claude",
		SessionID: "sess-rules",
		Type:      domain.EventSessionMeta,
		Timestamp: time.Now(),
		Meta: &domain.SessionMetaPayload{
			Name:        "通用规则感知会话",
			ProjectPath: workspace,
		},
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		snap := app.GetSnapshot()
		if snap.Rules != nil && snap.Rules.WorkspaceCount == 1 && snap.Rules.GlobalCount == 1 {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}

	snap := app.GetSnapshot()
	if snap.Rules == nil || snap.Rules.GlobalCount != 1 || snap.Rules.WorkspaceCount != 1 {
		t.Fatalf("未收到预期的规则感知结果: %+v", snap.Rules)
	}
	if len(snap.Rules.WorkspaceFiles) != 1 || snap.Rules.WorkspaceFiles[0] != "AGENTS.md" {
		t.Fatalf("工作区规则文件列表异常: %+v", snap.Rules)
	}

	// 开启隐私模式后，快照与手动刷新均不得暴露具体文件名列表
	priv := true
	if _, err := app.UpdateConfig(config.Patch{PrivacyMode: &priv}); err != nil {
		t.Fatal(err)
	}
	redactedSnap := app.GetSnapshot()
	if redactedSnap.Rules == nil || len(redactedSnap.Rules.GlobalFiles) != 0 || len(redactedSnap.Rules.WorkspaceFiles) != 0 {
		t.Fatalf("隐私模式快照不应暴露规则文件名列表: %+v", redactedSnap.Rules)
	}
	if redactedSnap.Rules.GlobalCount != 1 || redactedSnap.Rules.WorkspaceCount != 1 {
		t.Fatalf("隐私模式应保留命中计数: %+v", redactedSnap.Rules)
	}
	refreshed := app.RefreshAgentRules()
	if len(refreshed.GlobalFiles) != 0 || len(refreshed.WorkspaceFiles) != 0 || refreshed.WorkspaceCount != 1 {
		t.Fatalf("隐私模式下 RefreshAgentRules 返回异常: %+v", refreshed)
	}
}
