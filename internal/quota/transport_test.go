package quota

import (
	"github.com/ZhaoJun233/sidexis/internal/config"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestCredentialTransportBoundary(t *testing.T) {
	var received atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { received.Store(true) }))
	defer target.Close()
	var sent atomic.Bool
	local := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
		sent.Store(req.Header.Get("X-Test-Key") == "fixture")
		http.Redirect(writer, req, target.URL, 302)
	}))
	defer local.Close()
	manager := &Manager{client: local.Client(), envLookup: func(string) string { return "fixture" }}
	rule := config.QuotaRuleRecord{Endpoint: "http://localhost.invalid", SecretEnv: "TEST", AuthHeader: "X-Test-Key"}
	if _, err := manager.fetchHTTPQuota(t.Context(), rule, time.Now()); err == nil || !strings.Contains(err.Error(), "HTTPS") {
		t.Fatalf("远端未拒绝: %v", err)
	}
	rule.Endpoint = local.URL
	if _, err := manager.fetchHTTPQuota(t.Context(), rule, time.Now()); err == nil || received.Load() || !sent.Load() {
		t.Fatalf("回环或跳转策略异常: %v", err)
	}
	origin, _ := http.NewRequest("GET", "https://localhost/path", nil)
	for _, url := range []string{"http://localhost/path", "https://localhost:444/path", "https://other.invalid/path"} {
		next, _ := http.NewRequest("GET", url, nil)
		if checkRedirect(next, []*http.Request{origin}) == nil {
			t.Fatal(url)
		}
	}
	if !isLoopback("localhost") || !isLoopback("::1") || isLoopback("localhost.invalid") {
		t.Fatal("回环例外不准确")
	}
}
