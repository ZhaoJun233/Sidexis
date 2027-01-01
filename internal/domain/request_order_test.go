package domain

import (
	"testing"
	"time"
)

func TestCompareRequestEndWithCategoryUsesStableErrorOrder(t *testing.T) {
	at := time.Unix(100, 0)
	categories := []ErrorCategory{ErrorTimeout, ErrorNetwork, ErrorPermissionDenied, ErrorContextLimit, ErrorToolFailure, ErrorOther}
	for i := 0; i < len(categories); i++ {
		for j := 0; j < len(categories); j++ {
			got := CompareRequestEndWithCategory(RequestError, categories[i], at, RequestError, categories[j], at, true)
			want := 0
			if i < j {
				want = 1
			} else if i > j {
				want = -1
			}
			if got != want {
				t.Fatalf("%s versus %s: got %d, want %d", categories[i], categories[j], got, want)
			}
		}
	}
}

func TestCompareRequestEndWithCategoryKeepsTerminalOrder(t *testing.T) {
	at := time.Unix(100, 0)
	if got := CompareRequestEndWithCategory(RequestError, ErrorTimeout, at, RequestRateLimited, ErrorOther, at, true); got >= 0 {
		t.Fatalf("error must lose to rate limited, got %d", got)
	}
	if got := CompareRequestEndWithCategory(RequestRateLimited, ErrorOther, at, RequestError, ErrorTimeout, at, true); got <= 0 {
		t.Fatalf("rate limited must beat error, got %d", got)
	}
	if got := CompareRequestEndWithCategory(RequestError, ErrorTimeout, at, RequestError, ErrorOther, at, false); got != 0 {
		t.Fatalf("non-inclusive comparison must ignore category, got %d", got)
	}
}

func TestCompareRequestEndWithCategoryAndSummaryUsesStableSummaryOrder(t *testing.T) {
	at := time.Unix(100, 0)
	cases := []struct {
		name, next, prior string
		want              int
	}{
		{"non-empty beats empty", "upstream stage B", "", 1},
		{"empty loses to non-empty", "", "upstream stage B", -1},
		{"lexical order", "stage B", "stage A", 1},
		{"reverse lexical order", "stage A", "stage B", -1},
		{"same summary", "stage A", "stage A", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := CompareRequestEndWithCategoryAndSummary(RequestError, ErrorTimeout, tc.next, at, RequestError, ErrorTimeout, tc.prior, at, true)
			if got != tc.want {
				t.Fatalf("got %d, want %d", got, tc.want)
			}
		})
	}
	if got := CompareRequestEndWithCategoryAndSummary(RequestError, ErrorTimeout, "stage B", at, RequestError, ErrorNetwork, "stage A", at, true); got <= 0 {
		t.Fatalf("category must be decided before summary, got %d", got)
	}
}
