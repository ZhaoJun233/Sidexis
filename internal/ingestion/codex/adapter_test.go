package codex

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/domain"
)

func TestCodexErrorEventRequiresRequestIdentity(t *testing.T) {
	tracker := NewRolloutTracker()
	tracker.currentModel = "gpt-5-codex"
	for _, id := range []string{"", "r"} {
		events, _ := ParseRolloutLineWithTracker([]byte(`{"type":"event_msg","payload":{"type":"error","message":"generate failed","status_code":429,"response_id":"`+id+`"}}`), "mock", "s", "", time.Now(), tracker)
		if len(events) != 1+len(id) || events[0].Error.HTTPCode != 429 || id != "" && (events[1].RequestMetric.Status != "rate_limited" || events[1].RequestMetric.Model != tracker.currentModel) {
			t.Fatal(events)
		}
	}
}

func TestCodexHistoricalErrorUsage(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "sessions", "rollout-scan.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	const usage = `{"type":"token_usage_record","payload":{"response_id":"r","input_tokens":1000000,"cached_input_tokens":500000,"status":"pending"}}`
	const failure = `{"type":"event_msg","payload":{"type":"error","response_id":"r","status_code":429}}`
	for _, tc := range []struct {
		meta, errorModel, want string
		cost                   float64
	}{
		{`,"model":"gpt-5-codex"`, "", "gpt-5-codex", 1.375},
		{`,"model":"gpt-5-codex"`, `,"model":"gpt-4.1"`, "gpt-4.1", 1.875},
		{"", "", "", 0},
	} {
		log := `{"type":"session_meta","payload":{"id":"shared"` + tc.meta + "}}\n" + usage + "\n" + strings.Replace(failure, "}}", tc.errorModel+"}}", 1) + "\n"
		if err := os.WriteFile(path, []byte(log), 0600); err != nil {
			t.Fatal(err)
		}
		rows, err := ScanHistoricalRequests(t.Context(), root, "codex", time.Time{}, nil)
		if err != nil || len(rows) != 1 {
			t.Fatal(err, rows)
		}
		if r := rows[0]; r.Status != "rate_limited" || r.Model != tc.want || r.InputTokens != 500000 || r.CacheReadTokens != 500000 || r.HasCost != (tc.want != "") || r.CostUSD != tc.cost {
			t.Fatal(tc, r)
		}
	}
}

func TestCodexFailureEvidence(t *testing.T) {
	tracker := NewRolloutTracker()
	for _, tc := range []struct {
		fields, status string
		code           int
	}{
		{`"status":"failed","error":"generate src:429"`, "error", 0}, {`"status":"pending"`, "unknown", 0}, {`"error":{"status_code":529,"message":"overload"}`, "rate_limited", 529}, {`"status":"error","error":"` + strings.Repeat("界", 600) + `"`, "error", 0}, {`"status":"ok","error":"stale timeout"`, "ok", 0},
	} {
		ev, _ := ParseRolloutLineWithTracker([]byte(`{"type":"token_usage_record","payload":{"response_id":"same","isMock":true,`+tc.fields+`}}`), "mock", "s", "", time.Now(), tracker)
		if len(ev) != 1 {
			t.Fatal(ev)
		}
		m := ev[0].RequestMetric
		if ev[0].AdapterKind != "codex" || m.AdapterKind != "codex" || m.IsMock || m.Status != tc.status || m.HTTPCode != tc.code || len([]rune(m.ErrorSummary)) > 512 || m.Status == "ok" && m.ErrorSummary != "" {
			t.Errorf("%s %+v", tc.fields, m)
		}
	}
}

func TestParseRolloutLineTokenCountAndMeta(t *testing.T) {
	ts := time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)

	metaLine := []byte(`{"timestamp":"2026-04-01T12:00:00Z","type":"session_meta","payload":{"id":"codex-s1","cwd":"C:\\example\\Sidexis","model":"gpt-5-codex","context_window":475000}}`)
	evs, sid := ParseRolloutLine(metaLine, "Codex CLI", "fallback", "rollout.jsonl", ts)
	if sid != "codex-s1" {
		t.Fatalf("期望提取 sessionId=codex-s1，实际 %q", sid)
	}
	if len(evs) != 2 || evs[0].Source != "Codex CLI" || evs[0].Meta.ProjectName != "Sidexis" {
		t.Fatalf("session_meta 解析结果不符预期: %+v", evs)
	}
	if evs[1].Type != domain.EventCostState || evs[1].CostState.ContextWindow != 475000 {
		t.Fatalf("期望提取 context_window=475000，实际 %+v", evs[1])
	}

	tokenLine := []byte(`{"timestamp":"2026-04-01T12:00:05Z","type":"event_msg","payload":{"type":"token_count","info":{"model_context_window":475000,"last_token_usage":{"input_tokens":120000,"cached_input_tokens":80000,"cache_write_input_tokens":10000,"output_tokens":2000}}}}`)
	tokEvs, _ := ParseRolloutLine(tokenLine, "Codex CLI", sid, "rollout.jsonl", ts)
	if len(tokEvs) == 0 || tokEvs[0].Type != domain.EventTokenUsage {
		t.Fatalf("token_count 应产出 EventTokenUsage: %+v", tokEvs)
	}
	u := tokEvs[0].TokenUsage
	if u.InputTokens != 30000 || u.CacheReadTokens != 80000 || u.CacheCreationTokens != 10000 || u.OutputTokens != 2000 || u.NativeContextWindow != 475000 {
		t.Fatalf("token_count 拆分结果不符预期: %+v", u)
	}

	// 损坏 JSON 行应静默跳过不报错
	if badEvs, _ := ParseRolloutLine([]byte(`{"broken":`), "Codex CLI", sid, "rollout.jsonl", ts); len(badEvs) != 0 {
		t.Fatalf("坏行应返回空切片，实际 %+v", badEvs)
	}
}

func TestParseCodexRateLimitsAndTokenUsageRecordDedup(t *testing.T) {
	ts := time.Date(2026, 12, 11, 14, 0, 0, 0, time.UTC)
	tracker := NewRolloutTracker()

	rlLine := []byte(`{"timestamp":"2026-12-11T14:00:00Z","type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":82.5,"window_minutes":300,"resets_in_seconds":3600},"secondary":{"used_percent":35.0,"window_minutes":10080,"resets_in_seconds":86400}}}}`)
	evs, _ := ParseRolloutLineWithTracker(rlLine, "Codex CLI", "s1", "rollout.jsonl", ts, tracker)
	if len(evs) != 2 {
		t.Fatalf("期望解析主/副双窗口额度事件，实际 %d: %+v", len(evs), evs)
	}
	if evs[0].Type != domain.EventQuotaUpdate || evs[0].QuotaUpdate.Status != "warn" || evs[0].QuotaUpdate.Name != "Codex 5h 额度" {
		t.Fatalf("主窗口解析异常: %+v", evs[0].QuotaUpdate)
	}
	if evs[1].Type != domain.EventQuotaUpdate || evs[1].QuotaUpdate.Name != "Codex 7d 额度" {
		t.Fatalf("副窗口解析异常: %+v", evs[1].QuotaUpdate)
	}

	// token_usage_record 按 response_id 1:1 去重 + task_complete 回填 TTFT
	recLine := []byte(`{"timestamp":"2026-12-11T14:00:05Z","type":"token_usage_record","payload":{"response_id":"resp-99","model":"gpt-5-codex","input_tokens":5000,"cached_input_tokens":3000,"output_tokens":400,"duration_ms":4200}}`)
	r1, _ := ParseRolloutLineWithTracker(recLine, "Codex CLI", "s1", "rollout.jsonl", ts, tracker)
	if len(r1) != 1 || r1[0].RequestMetric.InputTokens != 2000 || !r1[0].RequestMetric.TTFTApproximate {
		t.Fatalf("token_usage_record 解析异常: %+v", r1)
	}

	tcLine := []byte(`{"timestamp":"2026-12-11T14:00:06Z","type":"event_msg","payload":{"type":"task_complete","response_id":"resp-99","time_to_first_token_ms":720}}`)
	r2, _ := ParseRolloutLineWithTracker(tcLine, "Codex CLI", "s1", "rollout.jsonl", ts, tracker)
	if len(r2) != 1 || r2[0].RequestMetric.TTFTMs != 720 || r2[0].RequestMetric.TTFTApproximate {
		t.Fatalf("task_complete TTFT 回填失败: %+v", r2)
	}
}
