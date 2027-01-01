// Package errcluster classifies confirmed failures using bounded evidence.
package errcluster

import (
	"regexp"

	"github.com/ZhaoJun233/sidexis/internal/domain"
)

type Input struct {
	IsError  bool
	Kind     string
	Status   string
	HTTPCode int
	ToolName string
	Summary  string
}

func words(pattern string) *regexp.Regexp { return regexp.MustCompile(`(?i)\b(?:` + pattern + `)\b`) }

var (
	contextLimit = words(`context_length_exceeded|maximum context length|prompt is too long|too many tokens|input exceeds context`)
	contextHint  = words(`context|tokens?|prompt`)
	permission   = words(`permission denied|user rejected|rejected by user|approval denied|unauthorized|forbidden|eacces|eperm`)
	canceled     = words(`context cancel(?:l)?ed|aborted`)
	timeout      = words(`timed out|timeout|deadline exceeded|context deadline|etimedout|gateway timeout`)
	network      = words(`econnrefused|econnreset|ehostunreach|no such host|connection reset|unexpected eof|tls handshake|x509|socket hang up|fetch failed`)
	tool         = words(`exit status|exit code|command failed`)
)

func Classify(in Input) domain.ErrorCategory {
	if !in.IsError || in.Status == "ok" {
		return ""
	}
	text := domain.ErrorSummary(in.Summary)
	code := in.HTTPCode
	if code == 0 {
		code = domain.SummaryHTTPCode(text)
	}
	switch {
	case contextLimit.MatchString(text) || code == 413 && contextHint.MatchString(text):
		return domain.ErrorContextLimit
	case in.Status == "rate_limited" || domain.IsRateLimit(code, text):
		return domain.ErrorRateLimit
	case code == 401 || code == 403 || permission.MatchString(text):
		return domain.ErrorPermissionDenied
	case canceled.MatchString(text):
		return domain.ErrorOther
	case code == 504 || timeout.MatchString(text):
		return domain.ErrorTimeout
	case code == 502 || code == 503 || network.MatchString(text):
		return domain.ErrorNetwork
	case in.Kind == "tool_result" || tool.MatchString(text):
		return domain.ErrorToolFailure
	default:
		return domain.ErrorOther
	}
}
