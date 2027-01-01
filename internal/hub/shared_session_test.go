package hub

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/domain"
)

func TestSharedSessionRetirement(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	h := New(Options{})
	go h.Run(ctx)
	now := time.Now()
	send := func(id string, instance uint64, ev domain.SessionEvent) {
		t.Helper()
		ev.SessionID = "shared"
		ev.SourceID = id
		ev.Source = "private-" + id
		ev.AdapterKind = "codex"
		ev.SourceInstanceID = instance
		select {
		case h.Events() <- ev:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	for i, id := range []string{"a", "b"} {
		instance := uint64(i + 1)
		send(id, instance, domain.SessionEvent{Type: domain.EventSessionMeta, Meta: &domain.SessionMetaPayload{ExplicitName: true, Name: "private-" + id, LogPath: "path-" + id}})
		send(id, instance, domain.SessionEvent{Type: domain.EventSubagentSpawn, Subagent: &domain.SubagentPayload{ID: "same-child", Name: "child-" + id}})
		send(id, instance, domain.SessionEvent{Type: domain.EventTokenUsage, TokenUsage: &domain.TokenUsagePayload{MessageID: "same", InputTokens: int64(i+1) * 123}})
		for n := 0; n < 500; n++ {
			send(id, instance, domain.SessionEvent{Type: domain.EventRequestMetric, Timestamp: now.Add(time.Duration(2*n+i) * time.Millisecond), RequestMetric: &domain.RequestMetricPayload{RequestID: strconv.Itoa(n), InputTokens: 1}})
		}
	}
	h.FocusProtocolSession(ctx, "shared")
	s := h.GetSnapshot(ctx)
	if len(s.Sessions) != 1 || s.ActiveSession == nil || len(s.ActiveSession.Requests) != 500 || s.ActiveSession.SourceID != "b" {
		t.Fatal("同标识未按最近 500 条展示")
	}
	for i, row := range s.ActiveSession.Requests {
		if row.SourceInstanceID != uint64(i%2+1) || row.ID != strconv.Itoa(250+i/2) {
			t.Fatal(i, row)
		}
	}
	raw, err := json.Marshal(domain.RedactSnapshot(s))
	if err != nil || strings.Contains(string(raw), "private-") || strings.Contains(string(raw), "path-") {
		t.Fatal("隐私来源泄漏", err)
	}
	h.RetireAdapter(ctx, "b", 2)
	send("b", 2, domain.SessionEvent{Type: domain.EventError, Error: &domain.ErrorPayload{Message: "late"}})
	v := h.GetSnapshot(ctx).ActiveSession
	if v == nil || v.SourceID != "a" || v.LogPath != "path-a" || len(v.Subagents) != 1 || v.Subagents[0].Name != "child-a" || v.Context.CurrentTokens != 123 || len(v.Requests) != 500 || v.ErrorCount != 0 {
		t.Fatal("保留来源上下文被覆盖")
	}
	for _, row := range v.Requests {
		if row.SourceInstanceID != 1 {
			t.Fatal(row)
		}
	}
	for _, entry := range v.Logs {
		if entry.SourceID != "a" {
			t.Fatal(entry)
		}
	}
	send("b", 3, domain.SessionEvent{Type: domain.EventRequestMetric, Timestamp: now.Add(time.Minute), RequestMetric: &domain.RequestMetricPayload{RequestID: "new", InputTokens: 7}})
	h.RetireAdapter(ctx, "b", 2)
	h.RetireAdapter(ctx, "a", 1)
	rows := h.GetAllSessionRequests(ctx, "shared")
	if len(rows) != 1 || rows[0].SourceInstanceID != 3 || rows[0].ID != "new" {
		t.Fatal(rows)
	}
	raw, err = json.Marshal(rows)
	if err != nil || strings.Contains(strings.ToLower(string(raw)), "instance") {
		t.Fatal(err, string(raw))
	}
	h.RetireAdapter(ctx, "b", 3)
	if len(h.GetSnapshot(ctx).Sessions) != 0 {
		t.Fatal("清理后仍有会话")
	}
}
