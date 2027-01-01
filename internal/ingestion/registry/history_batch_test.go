package registry

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/domain"
)

func TestHistoryBatchBoundaries(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "sessions", "year")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for i := 24; i >= 0; i-- {
		name := fmt.Sprintf("%02d", i)
		data := fmt.Sprintf(`{"type":"token_usage_record","payload":{"response_id":%q,"model":"gpt-5-codex","input_tokens":1}}`, name)
		if err := os.WriteFile(filepath.Join(dir, name+".jsonl"), []byte(data+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name                 string
		files, records, want int
		stop                 error
	}{
		{"exact", 25, 25, 25, nil}, {"file", 24, 25, 24, ErrHistoryLimit}, {"record", 25, 13, 13, ErrHistoryLimit}, {"cancel", 25, 25, 1, context.Canceled}, {"visit", 25, 25, 1, os.ErrInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			scan := new(HistoryRoots).Begin(false)
			n := 0
			err := scan.WalkHistory(ctx, domain.AgentSourceConfig{Kind: "codex", ID: "fixture", LogDir: root}, time.Time{}, nil, &HistoryBudget{Files: tc.files, Records: tc.records}, func(v domain.RequestMetricView, _ int) error {
				if v.ID != fmt.Sprintf("%02d", n) {
					t.Errorf("顺序 %d: %q", n, v.ID)
				}
				n++
				if tc.stop == context.Canceled {
					cancel()
				} else if tc.stop == os.ErrInvalid {
					return tc.stop
				}
				return nil
			})
			if !errors.Is(err, tc.stop) || n != tc.want {
				t.Fatal(err, n)
			}
		})
	}
}

func TestHistoryBatchClosesOnError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log.jsonl")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	batch := make([]historyFile, 12)
	for i := range batch {
		batch[i].open = func() (*os.File, error) { return os.Open(path) }
	}
	batch[1].open = func() (*os.File, error) { return nil, os.ErrPermission }
	visited := 0
	err := readHistoryBatch(t.Context(), batch, func(historyFile) error { visited++; return nil })
	if !errors.Is(err, os.ErrPermission) || visited != 1 {
		t.Fatal(err, visited)
	}
	for _, item := range batch {
		if item.file != nil && item.file.Fd() != ^uintptr(0) {
			t.Fatal("句柄未关闭")
		}
	}
}
