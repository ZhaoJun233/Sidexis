package errcluster

import (
	"github.com/ZhaoJun233/sidexis/internal/domain"
	"strings"
	"testing"
)

func TestClassify(t *testing.T) {
	for want, cases := range map[domain.ErrorCategory][]string{
		domain.ErrorContextLimit:     {"context_length_exceeded", "maximum context length", "prompt is too long", "too many tokens", "input exceeds context", "HTTP 413 tokens", "statusCode: 413 prompt", "context_length_exceeded HTTP 429"},
		domain.ErrorRateLimit:        {"HTTP 429", "status 429", "statusCode: 429", "HTTP 529", "too many requests", "Rate Limit", "rate_limit", "insufficient_quota", "quota exceeded", "overloaded_error", "rate limit permission denied"},
		domain.ErrorPermissionDenied: {"HTTP 401", "HTTP 403", "permission denied", "user rejected", "rejected by user", "approval denied", "unauthorized", "forbidden", "EACCES", "EPERM", "approval denied timeout"},
		domain.ErrorTimeout:          {"status 504", "timed out", "timeout", "deadline exceeded", "context deadline", "ETIMEDOUT", "gateway timeout", "timeout TLS handshake"},
		domain.ErrorNetwork:          {"HTTP 502", "HTTP 503", "ECONNREFUSED", "ECONNRESET", "EHOSTUNREACH", "no such host", "connection reset", "unexpected EOF", "TLS handshake", "x509", "socket hang up", "fetch failed", "command failed connection reset"},
		domain.ErrorToolFailure:      {"exit status 429", "exit code 403", "command failed"},
		domain.ErrorOther:            {"failed to generate response", "src.go:429", "request ID 429", "HTTP 4299", "mystatus 429", "HTTP 413 attachment", "context canceled", "aborted timeout", "timeouts", "not_forbidden", "x509anything", "prorate limit", "toolbox", strings.Repeat("界", 512) + " timeout"},
	} {
		for _, summary := range cases {
			in := Input{Summary: summary, ToolName: "timeout"}
			if Classify(in) != "" {
				t.Errorf("nonerror %q", summary)
			}
			in.IsError = true
			if got := Classify(in); got != want {
				t.Errorf("%q: %q want %q", summary, got, want)
			}
		}
	}
	for _, tc := range []struct {
		in   Input
		want domain.ErrorCategory
	}{
		{Input{Status: "ok", HTTPCode: 429}, ""}, {Input{Status: "rate_limited"}, domain.ErrorRateLimit}, {Input{HTTPCode: 529}, domain.ErrorRateLimit}, {Input{HTTPCode: 413}, domain.ErrorOther}, {Input{HTTPCode: 413, Summary: "context"}, domain.ErrorContextLimit}, {Input{Kind: "tool_result"}, domain.ErrorToolFailure}, {Input{Kind: "tool_result", Summary: "approval denied"}, domain.ErrorPermissionDenied}, {Input{Kind: "tool_result", Summary: "aborted"}, domain.ErrorOther},
	} {
		tc.in.IsError = true
		if got := Classify(tc.in); got != tc.want {
			t.Errorf("%+v got %s", tc.in, got)
		}
	}
}
