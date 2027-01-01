package transcript

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/domain"
	"github.com/ZhaoJun233/sidexis/internal/ingestion"
)

type Adapter struct {
	Kind, Root, Source string
}

func (adapter Adapter) Name() string { return adapter.Source }

func Match(kind, rel string) bool {
	path := strings.ToLower(filepath.ToSlash(rel))
	name := filepath.Base(path)
	switch kind {
	case "pi":
		return strings.HasSuffix(name, ".jsonl") && strings.Count(path, "/") <= 1
	case "copilot":
		return name == "events.jsonl" && strings.Count(path, "/") == 1
	case "antigravity":
		return strings.HasSuffix(path, "/logs/transcript_full.jsonl")
	case "cursor":
		return strings.Contains(path, "/agent-transcripts/") && strings.HasSuffix(name, ".jsonl") && !strings.Contains(path, "/subagents/")
	case "qwen":
		return strings.Contains(path, "/chats/") && strings.HasSuffix(name, ".jsonl")
	case "gemini":
		return strings.Contains(path, "/chats/") && (strings.HasSuffix(name, ".jsonl") || strings.HasPrefix(name, "session-") && strings.HasSuffix(name, ".json"))
	case "cline", "roo", "kilo":
		return name == "ui_messages.json" && strings.Count(path, "/") == 1
	case "opencode":
		return strings.HasPrefix(name, "msg_") && strings.HasSuffix(name, ".json") && strings.Count(path, "/") == 1
	}
	return false
}

func (adapter Adapter) skip(rel string) bool {
	name := strings.ToLower(filepath.Base(rel))
	if name == "node_modules" || name == ".git" || name == "transcripts" || name == "subagents" {
		return true
	}
	depth := strings.Count(filepath.ToSlash(rel), "/")
	switch adapter.Kind {
	case "cursor":
		return depth > 2 || depth == 1 && name != "agent-transcripts"
	case "gemini", "qwen":
		return depth > 1 || depth == 1 && name != "chats"
	case "antigravity":
		return depth > 2 || depth == 2 && name != "logs"
	default:
		return depth > 0
	}
}

type reader struct {
	snapshot []byte
	tail     *ingestion.FileTailer
	line     int
	seen     map[string][32]byte
	meta     bool
}

func (adapter Adapter) Start(ctx context.Context, out chan<- domain.SessionEvent) error {
	watch := ingestion.NewWatcher(ingestion.WatcherOptions{RootDir: adapter.Root, SkipDir: adapter.skip,
		MatchFile: func(rel string) bool { return Match(adapter.Kind, rel) },
	})
	files := map[string]*reader{}
	changes := make(chan ingestion.WatchEvent, 64)
	done := make(chan error, 1)
	go func() { done <- watch.Run(ctx, changes) }()
	for {
		select {
		case <-ctx.Done():
			return <-done
		case err := <-done:
			return err
		case change := <-changes:
			state := files[change.Path]
			if state == nil {
				if time.Since(change.ModTime) > 24*time.Hour {
					continue
				}
				state = &reader{seen: make(map[string][32]byte)}
				files[change.Path] = state
			}
			adapter.read(ctx, change.Path, change.ModTime, state, func(event domain.SessionEvent) {
				select {
				case out <- event:
				case <-ctx.Done():
				}
			})
		}
	}
}

func (adapter Adapter) read(ctx context.Context, path string, modified time.Time, state *reader, send func(domain.SessionEvent)) {
	info, err := os.Lstat(path)
	if err != nil || !ingestion.WithinRoot(adapter.Root, path, false) {
		return
	}
	identity, err := ingestion.ResolveRealPath(path)
	if err != nil {
		return
	}
	if adapter.Kind == "opencode" {
		identity = filepath.Dir(identity)
	}
	if adapter.Kind == "gemini" {
		identity = strings.TrimSuffix(identity, filepath.Ext(identity))
	}
	digest := sha256.Sum256([]byte(strings.ToLower(identity)))
	session := fmt.Sprintf("%s-%x", adapter.Kind, digest[:12])
	consume := func(raw []byte, index int) {
		if ctx.Err() != nil {
			return
		}
		record := decode(adapter.Kind, raw)
		if record == nil {
			return
		}
		if record.at.IsZero() {
			record.at = modified
		}
		if record.id == "" {
			record.id = fmt.Sprint(index)
		}
		key := session + ":" + record.id
		if state.seen != nil {
			digest := sha256.Sum256(raw)
			if state.seen[key] == digest {
				return
			}
			state.seen[key] = digest
		}
		event := domain.SessionEvent{SessionID: session, Source: adapter.Source, Timestamp: record.at}
		if !state.meta || record.project != "" {
			meta := event
			meta.Type = domain.EventSessionMeta
			meta.Meta = &domain.SessionMetaPayload{LogPath: path, ProjectPath: record.project, Model: record.model}
			send(meta)
			state.meta = true
		}
		record.emit(event, key, send)
	}
	if strings.EqualFold(filepath.Ext(path), ".jsonl") {
		if state.snapshot != nil {
			for line := range bytes.Lines(state.snapshot) {
				if ctx.Err() != nil || line[len(line)-1] != '\n' {
					return
				}
				state.line++
				consume(bytes.TrimSuffix(line, []byte{'\n'}), state.line)
			}
			return
		}
		if state.tail == nil {
			state.tail = ingestion.NewFileTailer(path)
			state.line = 0
		}
		lines, rotated, err := state.tail.ReadBatch(adapter.Root)
		if rotated {
			state.line = 0
			state.meta = false
			clear(state.seen)
		}
		if err != nil {
			return
		}
		for _, line := range lines {
			state.line++
			consume(line, state.line)
			if ctx.Err() != nil {
				break
			}
		}
		return
	}
	data := state.snapshot
	if data == nil {
		if info.Size() > 64<<20 {
			return
		}
		data, err = ingestion.ReadLog(adapter.Root, path)
		if err != nil {
			return
		}
	}
	var rows []json.RawMessage
	switch adapter.Kind {
	case "gemini":
		if ingestion.WithinRoot(adapter.Root, path+"l", false) {
			return
		}
		var chat struct{ Messages []json.RawMessage }
		if json.Unmarshal(data, &chat) != nil {
			return
		}
		rows = chat.Messages
	case "opencode":
		rows = []json.RawMessage{data}
	default:
		if json.Unmarshal(data, &rows) != nil {
			return
		}
	}
	for index, row := range rows {
		consume(row, index)
	}
}

// VisitSnapshot 只解析调用方限量读取的同一份内容，不再重新打开日志。
func (adapter Adapter) VisitSnapshot(ctx context.Context, path string, data []byte, modified, since time.Time, pricing []domain.ModelPricingRule, visit func(domain.RequestMetricView) error) error {
	if len(data) == 0 {
		return ctx.Err()
	}
	return adapter.visitHistory(ctx, path, &reader{snapshot: data}, modified, since, pricing, visit)
}

func (adapter Adapter) visitHistory(ctx context.Context, path string, state *reader, modified, since time.Time, pricing []domain.ModelPricingRule, visit func(domain.RequestMetricView) error) error {
	name := filepath.Base(filepath.Dir(path))
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var failure error
	adapter.read(ctx, path, modified, state, func(event domain.SessionEvent) {
		if event.Meta != nil && event.Meta.ProjectPath != "" {
			name = filepath.Base(event.Meta.ProjectPath)
		}
		m := event.RequestMetric
		if m == nil || event.Timestamp.Before(since) || failure != nil {
			return
		}
		cost, known := domain.EstimateCostUSDWithRules(m.Model, pricing, m.InputTokens, m.CacheCreationTokens, m.CacheReadTokens, m.OutputTokens)
		rate, approx := domain.CalculateTokensPerSec(m.OutputTokens, m.TotalDurationMs, m.TTFTMs, m.TTFTApproximate)
		failure = visit(domain.RequestMetricView{CompletedAt: event.Timestamp, ID: m.RequestID, SessionID: event.SessionID, SessionName: name, Source: adapter.Source, Model: m.Model, TimestampMs: event.Timestamp.UnixMilli(), InputTokens: m.InputTokens, OutputTokens: m.OutputTokens, CacheReadTokens: m.CacheReadTokens, CacheCreationTokens: m.CacheCreationTokens, TotalDurationMs: m.TotalDurationMs, TTFTMs: m.TTFTMs, TTFTApproximate: m.TTFTApproximate, TokensPerSec: rate, TokensPerSecApprox: approx, CostUSD: cost, HasCost: known, Status: m.Status, ErrorSummary: m.ErrorSummary})
		if failure != nil {
			cancel()
		}
	})
	if failure != nil {
		return failure
	}
	return ctx.Err()
}

func (adapter Adapter) History(ctx context.Context, since time.Time, pricing []domain.ModelPricingRule) ([]domain.RequestMetricView, error) {
	root, err := ingestion.ResolveRealPath(adapter.Root)
	if err != nil || root == "" {
		return nil, ctx.Err()
	}
	var rows []domain.RequestMetricView
	indices := make(map[string]int)
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if walkErr != nil || path == root {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil
		}
		if entry.IsDir() {
			if adapter.skip(rel) {
				return filepath.SkipDir
			}
			return nil
		}
		if !Match(adapter.Kind, rel) {
			return nil
		}
		info, err := entry.Info()
		if err != nil || info.ModTime().Before(since) {
			return nil
		}
		return adapter.visitHistory(ctx, path, &reader{}, info.ModTime(), since, pricing, func(row domain.RequestMetricView) error {
			if index, ok := indices[row.ID]; ok {
				rows[index] = row
			} else {
				indices[row.ID] = len(rows)
				rows = append(rows, row)
			}
			return nil
		})
	})
	return rows, err
}
