package hub

import (
	"github.com/ZhaoJun233/sidexis/internal/config"
	"github.com/ZhaoJun233/sidexis/internal/domain"
	"strings"
	"testing"
	"time"
)

func TestPendingProtocolAndInternalPath(t *testing.T) {
	for _, mode := range []string{"discover", "manual", "expired"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			clock := newFakeClock(time.Now())
			cfg := config.DefaultConfig()
			cfg.PrivacyMode = true
			engine := New(Options{Clock: clock.Now, InitialConfig: cfg})
			go engine.Run(ctx)
			send := func(id string) {
				engine.Events() <- domain.SessionEvent{Type: domain.EventSessionMeta, SessionID: id, Source: "mock", Timestamp: clock.Now(), Meta: &domain.SessionMetaPayload{LogPath: `C:\Users\Demo\log`, ProjectPath: `C:\Users\Demo\project`}}
			}
			engine.FocusProtocolSession(ctx, "target")
			send("other")
			if mode == "manual" {
				engine.SelectSession(ctx, "other")
			}
			if mode == "expired" {
				clock.Advance(time.Minute)
				engine.TickNow(ctx)
			}
			send("target")
			snap := engine.GetSnapshot(ctx)
			if mode == "discover" && (!snap.Pinned || snap.ActiveSessionID != "target") {
				t.Fatal(snap)
			}
			if mode == "manual" && snap.ActiveSessionID != "other" || mode == "expired" && snap.Pinned {
				t.Fatal(snap)
			}
			if strings.Contains(snap.ActiveSession.LogPath, "Demo") || engine.SessionPath(ctx, "target", "log") != `C:\Users\Demo\log` || engine.SessionPath(ctx, "target", "project") != `C:\Users\Demo\project` || engine.SessionPath(ctx, "target", "other") != "" {
				t.Fatal("脱敏与内部定位混淆")
			}
		})
	}
}
func TestQuietTimerPush(t *testing.T) {
	ctx := t.Context()
	clock := newFakeClock(time.Now())
	snapshots := make(chan domain.AppSnapshot, 16)
	engine := New(Options{InitialConfig: config.DefaultConfig(), Clock: clock.Now, ThrottleInterval: time.Millisecond, OnSnapshot: func(snap domain.AppSnapshot) { snapshots <- snap }})
	go engine.Run(ctx)
	receive := func() domain.AppSnapshot {
		select {
		case snap := <-snapshots:
			return snap
		case <-time.After(time.Second):
			t.Fatal("未推送")
			return domain.AppSnapshot{}
		}
	}
	engine.Events() <- domain.SessionEvent{Type: domain.EventSessionMeta, SessionID: "main", Source: "mock", Timestamp: clock.Now()}
	receive()
	clock.Advance(5 * time.Minute)
	engine.TickNow(ctx)
	if receive().Sessions[0].Status != "idle" {
		t.Fatal("没有进入空闲")
	}
	engine.Events() <- domain.SessionEvent{Type: domain.EventSubagentSpawn, SessionID: "main", Source: "mock", Timestamp: clock.Now(), Subagent: &domain.SubagentPayload{ID: "sub", Status: domain.SubagentRunning}}
	receive()
	clock.Advance(time.Second)
	engine.TickNow(ctx)
	if receive().ActiveSession.Subagents[0].DurationMs != 1000 {
		t.Fatal("子任务未跳秒")
	}
}
