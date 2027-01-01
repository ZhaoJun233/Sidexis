package quota

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/config"
)

type quotaTransport func(*http.Request) (*http.Response, error)

func (f quotaTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func quotaResponse(status int, text string) *http.Response {
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(text))}
}
func externalConfig() config.Config {
	cfg := config.DefaultConfig()
	cfg.QuotaRules = []config.QuotaRuleRecord{{ID: "x", Kind: config.QuotaKindNewAPI, Endpoint: "https://private.invalid", Enabled: true}}
	return cfg
}

func TestNoTransportForUnsafeRules(t *testing.T) {
	cfg := externalConfig()
	var sent atomic.Int32
	opts := Options{Client: &http.Client{Transport: quotaTransport(func(*http.Request) (*http.Response, error) { sent.Add(1); return nil, errors.New("private.invalid") })}, EnvLookup: func(string) string { return "Bearer sk-proj-fixture" }, Decrypt: func(string) (string, error) { return "", errors.New("private.invalid") }}
	for _, tc := range []struct{ endpoint, env, cipher, code string }{
		{"http://remote.invalid", "", "", "invalid_endpoint"}, {"http://remote.invalid", "TEST", "", "invalid_endpoint"}, {"http://remote.invalid", "", "cipher", "invalid_endpoint"},
		{"https://a.invalid/%zz", "", "", "invalid_endpoint"}, {"https://a.invalid/?token=private", "", "", "invalid_endpoint"},
		{"https://a.invalid", "${GH_TOKEN}", "", "auth_rejected"}, {"https://a.invalid", "A-B", "", "auth_rejected"}, {"https://a.invalid", "TEST", "cipher", "auth_rejected"},
		{"https://a.invalid", "TEST", "", "auth_rejected"}, {"https://a.invalid", "", "cipher", "auth_rejected"},
	} {
		r := &cfg.QuotaRules[0]
		r.Endpoint, r.SecretEnv, r.EncryptedSecret = tc.endpoint, tc.env, tc.cipher
		v := NewManager(cfg, opts).PollOnce(t.Context(), true)[0]
		if sent.Load() != 0 || v.ErrorCode != tc.code || v.ErrorMessage != (quotaError{code: ErrorCode(tc.code)}).Error() {
			t.Fatal(tc, v, sent.Load())
		}
	}
}

type blockedReader struct{ ctx context.Context }

func (r blockedReader) Read([]byte) (int, error) { <-r.ctx.Done(); return 0, r.ctx.Err() }

func TestClosedErrorsAndTotalTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, tc := range []struct {
			status    int
			code, msg string
		}{
			{0, "network_error", "网络连接失败"}, {200, "parse_failed", "响应格式无法解析"}, {201, "parse_failed", "响应格式无法解析"}, {202, "timeout", "查询超时"}, {302, "redirect_blocked", "已拦截不安全跳转"}, {401, "auth_rejected", "凭据被拒绝"}, {502, "http_status", "接口返回 HTTP 502"}, {999, "network_error", "网络连接失败"},
		} {
			start := time.Now()
			client := &http.Client{Transport: quotaTransport(func(r *http.Request) (*http.Response, error) {
				resp := quotaResponse(tc.status, "private.invalid secret")
				switch tc.status {
				case 0:
					return nil, errors.New("private.invalid secret")
				case 201:
					resp = quotaResponse(201, strings.Repeat(" ", maxResponseBytes)+`{"data":{"used":1,"limit":2}}`)
				case 202:
					time.Sleep(3 * time.Second)
					resp.Body = io.NopCloser(blockedReader{r.Context()})
				case 302:
					resp.Header.Set("Location", "https://else.invalid/secret")
				}
				return resp, nil
			})}
			v := NewManager(externalConfig(), Options{Client: client}).PollOnce(t.Context(), true)[0]
			if v.ErrorCode != tc.code || v.ErrorMessage != tc.msg || tc.status == 202 && time.Since(start) != 10*time.Second {
				t.Fatal(tc, v, time.Since(start))
			}
		}
	})
}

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
	if _, err := manager.fetchHTTPQuota(t.Context(), rule, time.Now()); err == nil || err.Error() != "查询地址不安全或格式无效" {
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
