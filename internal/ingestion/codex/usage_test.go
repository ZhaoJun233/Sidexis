package codex

import (
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/domain"
)

func TestCounterObservations(t *testing.T) {
	tracker := NewRolloutTracker()
	now := time.Now()
	parse := func(raw string) []domain.SessionEvent {
		now = now.Add(time.Second)
		evs, _ := ParseRolloutLineWithTracker([]byte(raw), "src", "shared", "", now, tracker)
		return evs
	}
	count := func(total int64) []domain.SessionEvent {
		return parse(fmt.Sprintf(`{"type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":5,"window_minutes":300}},"info":{"last_token_usage":{"input_tokens":1000000},"total_token_usage":{"input_tokens":%d}}}}`, total))
	}
	for _, n := range []int64{1000000, 1000000, 2000000, 1000000} {
		evs := count(n)
		if len(evs) < 3 {
			t.Fatal(evs)
		}
		u := evs[len(evs)-2].TokenUsage
		if u.MessageID != "" || u.InputTokens != 1000000 || evs[len(evs)-1].CostState.InputTokens < n {
			t.Fatal(u, evs)
		}
	}
	if got := count(1); got[len(got)-1].CostState.InputTokens != 2000000 {
		t.Fatal(got)
	}
	tracker = NewRolloutTracker()
	if got := count(1); got[len(got)-1].CostState.InputTokens != 1 {
		t.Fatal(got)
	}
	got := parse(`{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":10,"cached_input_tokens":6,"cache_write_input_tokens":4,"output_tokens":2}}}}`)
	if len(got) != 1 || got[0].CostState.InputTokens != 0 || got[0].CostState.CacheReadTokens != 6 || got[0].CostState.CacheCreationTokens != 4 || got[0].CostState.OutputTokens != 2 {
		t.Fatal(got)
	}
	for _, id := range []string{"a", "b"} {
		evs := parse(fmt.Sprintf(`{"type":"event_msg","payload":{"type":"token_count","response_id":%q,"info":{"last_token_usage":{"input_tokens":10}}}}`, id))
		if evs[0].TokenUsage.MessageID != id {
			t.Fatal(evs)
		}
	}
}

func TestAllocationCorrection(t *testing.T) {
	tracker := NewRolloutTracker()
	for _, fields := range []string{`"cached_input_tokens":5`, `"input_tokens":10`, `"cache_write_input_tokens":3`, `"input_tokens":10,"cached_input_tokens":0`} {
		evs, _ := ParseRolloutLineWithTracker([]byte(`{"type":"token_usage_record","payload":{"response_id":"r",`+fields+`}}`), "src", "id", "", time.Now(), tracker)
		if len(evs) != 1 {
			t.Fatal(fields)
		}
	}
	m := tracker.seenResponses["r"]
	if m.InputTokens != 2 || m.CacheReadTokens != 5 || m.CacheCreationTokens != 3 {
		t.Fatal(m)
	}
	a := domain.InputAllocation{Total: math.MaxInt64, Read: math.MaxInt64, Write: math.MaxInt64}
	if input, read, write := a.Split(); input != 0 || read != math.MaxInt64 || write != 0 {
		t.Fatal(input, read, write)
	}
}
