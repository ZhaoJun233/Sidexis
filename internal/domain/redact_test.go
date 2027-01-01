package domain

import (
	"strings"
	"testing"
)

func TestRedactText(t *testing.T) {
	cases := []struct {
		name     string
		input    string
		contains []string
		excludes []string
	}{
		{
			name:     "Windows反斜杠与跨盘路径",
			input:    `read C:\Users\alice\project\main.go and D:\Users\bob\.claude\sessions`,
			contains: []string{`C:\Users\<user>\project\main.go`, `D:\Users\<user>\.claude\sessions`},
			excludes: []string{"alice", "bob"},
		},
		{
			name:     "JSON双反斜杠转义路径",
			input:    `{"path":"C:\\Users\\alice\\secret.txt"}`,
			contains: []string{`C:\\Users\\<user>\\secret.txt`},
			excludes: []string{"alice"},
		},
		{
			name:     "正斜杠Windows与Unix路径",
			input:    `open C:/Users/alice/app.ts and /Users/charlie/.zshrc and /home/dave/work`,
			contains: []string{`C:/Users/<user>/app.ts`, `/Users/<user>/.zshrc`, `/home/<user>/work`},
			excludes: []string{"alice", "charlie", "dave"},
		},
		{
			name:     "常见API密钥与Bearer凭据",
			input:    `Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.payload.sig key=sk-ant-api03-abcdef1234567890 gh=ghp_1234567890abcdef1234`,
			contains: []string{"Bearer [REDACTED]", "key=[REDACTED]", "gh=[REDACTED]"},
			excludes: []string{"eyJhbGci", "sk-ant-api03", "ghp_1234567890"},
		},
		{
			name:     "标准UUID与普通文本不被误伤",
			input:    `sessionId=3dec6ffc-abfd-49f6-b66c-5c111b3732ec tool=Read`,
			contains: []string{"3dec6ffc-abfd-49f6-b66c-5c111b3732ec", "tool=Read"},
			excludes: []string{"[REDACTED]"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := RedactText(tc.input)
			for _, want := range tc.contains {
				if !strings.Contains(got, want) {
					t.Errorf("期望包含 %q，实际输出 %q", want, got)
				}
			}
			for _, forbid := range tc.excludes {
				if strings.Contains(got, forbid) {
					t.Errorf("不应残留敏感词 %q，实际输出 %q", forbid, got)
				}
			}
		})
	}
}

func TestRedactSnapshotDoesNotMutateOriginal(t *testing.T) {
	orig := AppSnapshot{
		Sessions: []SessionSummary{
			{ID: "s1", Name: `C:\Users\alice\repo`, ProjectPath: `D:\Users\alice\repo`},
		},
		ActiveSession: &SessionView{
			ID:          "s1",
			Name:        `C:\Users\alice\repo`,
			ProjectPath: `D:\Users\alice\repo`,
			LogPath:     `C:\Users\alice\.claude\projects\p\s1.jsonl`,
			Logs: []LogEntry{
				{ID: "l1", Summary: "Bearer secretToken123456", RawPayload: `{"key":"sk-1234567890abcdef"}`},
			},
		},
	}

	redacted := RedactSnapshot(orig)
	if strings.Contains(redacted.ActiveSession.ProjectPath, "alice") {
		t.Fatalf("快照路径未脱敏: %s", redacted.ActiveSession.ProjectPath)
	}
	if redacted.ActiveSession.Logs[0].RawPayload != "" || redacted.ActiveSession.Logs[0].Summary != "" {
		t.Fatalf("日志密钥未脱敏: %s", redacted.ActiveSession.Logs[0].RawPayload)
	}
	if !strings.Contains(orig.ActiveSession.ProjectPath, "alice") {
		t.Fatal("原始快照不应被就地修改")
	}
}

func TestRedactSnapshotExtendedFieldsAndDiscoveredAgents(t *testing.T) {
	orig := AppSnapshot{
		Sessions: []SessionSummary{
			{
				ID:          "s1",
				Name:        `C:\Users\alice\work`,
				DefaultName: `D:\Users\bob\default`,
				ProjectPath: `C:\Users\alice\work`,
			},
		},
		ActiveSession: &SessionView{
			ID:          "s1",
			Name:        `C:\Users\alice\work`,
			DefaultName: `D:\Users\bob\default`,
			ProjectPath: `C:\Users\alice\work`,
		},
		Config: ConfigSummary{
			Agents: []AgentSourceConfig{
				{ID: "a1", Name: "Claude", Kind: "claude", LogDir: `C:\Users\alice\.claude`, Enabled: true},
			},
			HiddenSessions: []HiddenSessionView{
				{SessionID: "h1", Name: `调试 C:\Users\alice\secret`, Source: "claude", HiddenAtMs: 1000},
			},
		},
	}

	redacted := RedactSnapshot(orig)
	if strings.Contains(redacted.Sessions[0].DefaultName, "bob") {
		t.Fatalf("Sessions.DefaultName 未脱敏: %s", redacted.Sessions[0].DefaultName)
	}
	if strings.Contains(redacted.ActiveSession.DefaultName, "bob") {
		t.Fatalf("ActiveSession.DefaultName 未脱敏: %s", redacted.ActiveSession.DefaultName)
	}
	if strings.Contains(redacted.Config.Agents[0].LogDir, "alice") {
		t.Fatalf("Config.Agents.LogDir 未脱敏: %s", redacted.Config.Agents[0].LogDir)
	}
	if strings.Contains(redacted.Config.HiddenSessions[0].Name, "alice") {
		t.Fatalf("Config.HiddenSessions.Name 未脱敏: %s", redacted.Config.HiddenSessions[0].Name)
	}
	// 原对象未被修改
	if !strings.Contains(orig.Config.Agents[0].LogDir, "alice") {
		t.Fatal("原 Config.Agents.LogDir 不应被就地修改")
	}

	discovered := []DiscoveredAgentView{
		{
			CandidateID:     "cand-1",
			DetectedPath:    `C:\Users\alice\.codex-work`,
			RealLogPath:     `D:\Users\alice\.codex\sessions`,
			SharedWithLabel: `C:\Users\alice\.codex`,
		},
	}
	redactedDisc := RedactDiscoveredAgents(discovered)
	if strings.Contains(redactedDisc[0].DetectedPath, "alice") ||
		strings.Contains(redactedDisc[0].RealLogPath, "alice") ||
		strings.Contains(redactedDisc[0].SharedWithLabel, "alice") {
		t.Fatalf("DiscoveredAgentView 路径未脱敏: %+v", redactedDisc[0])
	}
	if !strings.Contains(discovered[0].DetectedPath, "alice") {
		t.Fatal("原 DiscoveredAgentView 不应被就地修改")
	}
}
