package query

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/config"
	"github.com/ZhaoJun233/sidexis/internal/domain"
)

func TestSourceRevisionRejectsLateRows(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	source := func(revision uint64) config.Config {
		dir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dir, "sessions"), 0700); err != nil {
			t.Fatal(err)
		}
		return config.Config{SourceRevision: revision, Agents: []domain.AgentSourceConfig{{ID: "a", Kind: "codex", LogDir: dir, Enabled: true}}}
	}
	prev, next := source(1), source(2)
	entered, release := make(chan struct{}), make(chan struct{})
	rows := []domain.RequestMetricView{{ID: "old", SourceID: "a", AdapterKind: "codex", SourceRoot: prev.Agents[0].LogDir, TimestampMs: time.Now().UnixMilli(), InputTokens: 110000}, {ID: "new", SourceID: "a", AdapterKind: "codex", SourceRoot: next.Agents[0].LogDir, TimestampMs: time.Now().UnixMilli(), InputTokens: 300}}
	svc := NewService(Options{LiveProvider: func(ctx context.Context, _ string) []domain.RequestMetricView {
		select {
		case <-entered:
		default:
			close(entered)
			select {
			case <-release:
			case <-ctx.Done():
			}
		}
		return rows
	}})
	svc.SwitchSources(1, nil)
	result := make(chan error, 1)
	go func() { _, err := svc.Query(ctx, prev, RangeToday, "", true); result <- err }()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	ready := make(chan struct{})
	svc.SwitchSources(2, ready)
	close(release)
	if err := <-result; !errors.Is(err, errSourceChanged) {
		t.Fatal(err)
	}
	close(ready)
	for _, window := range []string{RangeCurrent, RangeToday, Range7Days} {
		q, err := svc.Query(ctx, next, window, "session", false)
		if err != nil || len(q.Items) != 1 || q.Items[0].ID != "new" {
			t.Fatal(window, q, err)
		}
	}
	if _, err := svc.ComputeBudgetUsage(ctx, prev, "daily", "global"); !errors.Is(err, errSourceChanged) {
		t.Fatal(err)
	}
}
