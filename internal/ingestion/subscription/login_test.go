package subscription

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

const script = `{"id":1,"result":{}}
{"id":2,"result":{"type":"chatgpt","loginId":"abc","authUrl":"https://auth.openai.com/oauth/authorize"}}
{"method":"account/login/completed","params":{"loginId":"other","success":false}}
{"method":"account/login/completed","params":{"loginId":"abc","success":true}}
{"id":3,"result":{"account":{"type":"chatgpt","email":"User@example.invalid","workspaceName":"A","planType":"plus"}}}
`

func TestCodex(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "never-inherit")
	cmd := codexCommand(`C:\test\codex.exe`, t.TempDir())
	if strings.Contains(strings.Join(cmd.Env, " "), "never-inherit") || !strings.Contains(strings.Join(cmd.Args, " "), "ephemeral") {
		t.Fatal("登录环境未隔离")
	}
	var sent strings.Builder
	open := func(string) error { return nil }
	got, err := codexSession(t.Context(), strings.NewReader(script+`{"id":4,"result":{"rateLimits":{"primary":{"usedPercent":41}},"rateLimitsByLimitId":{"a":{"primary":{"usedPercent":100,"resetsAt":1900000000},"secondary":{"usedPercent":25,"windowDurationMins":300}},"b":{"primary":{},"credits":{"balance":"1.5"}}}}}`+"\n"), &sent, open)
	if err != nil || got.Plan != "plus" || got.Subject != "user@example.invalid\x00A" || len(got.Pools) != 4 || *got.Pools[0].Remaining != 0 || got.Pools[0].ResetAt.Unix() != 1900000000 || *got.Pools[1].Remaining != 75 || got.Pools[2].Remaining != nil || *got.Pools[3].Remaining != 1.5 {
		t.Fatal(got, err)
	}
	for _, method := range []string{"initialize", "account/login/start", "account/read", "account/rateLimits/read"} {
		if !strings.Contains(sent.String(), method) {
			t.Fatal(method)
		}
	}
	got, err = codexSession(t.Context(), strings.NewReader(script+`{"id":4,"error":{"message":"private"}}`+"\n"), io.Discard, open)
	if err != nil || got.Plan != "plus" || len(got.Pools) != 0 {
		t.Fatal("无法区分套餐和额度")
	}
	for _, bad := range []string{strings.Replace(script, "auth.openai.com", "auth.openai.com.invalid", 1), strings.Replace(script, "true", "false", 1), strings.Replace(script, "User@example.invalid", "", 1), "bad\n"} {
		sent.Reset()
		if _, err := codexSession(t.Context(), strings.NewReader(bad), &sent, open); err == nil || strings.Contains(sent.String(), "rateLimits/read") {
			t.Fatal("错误登录仍查询额度")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	sent.Reset()
	_, err = codexSession(ctx, strings.NewReader(script), &sent, func(string) error { cancel(); return nil })
	if err == nil || !strings.Contains(sent.String(), "account/login/cancel") {
		t.Fatal("未取消")
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (r roundTrip) RoundTrip(q *http.Request) (*http.Response, error) { return r(q) }

func TestKilo(t *testing.T) {
	for _, mode := range []string{"ok", "denied", "scope", "redirect", "timeout"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			var challenge string
			open := func(raw string) error {
				u, err := url.Parse(raw)
				if err != nil || u.Query().Get("scope") != scope || u.Query().Get("redirect_uri") != callback || u.Query().Get("code_challenge_method") != "S256" {
					t.Fatal(raw)
				}
				challenge = u.Query().Get("code_challenge")
				params := url.Values{"code": {"grant"}, "state": {u.Query().Get("state")}, "iss": {issuer}}
				for _, key := range []string{"iss", "state"} {
					old := params.Get(key)
					params.Set(key, "invalid")
					resp, err := http.Get(callback + "?" + params.Encode())
					if err != nil || resp.StatusCode != 400 {
						t.Fatal(err)
					}
					resp.Body.Close()
					params.Set(key, old)
				}
				if mode == "timeout" {
					cancel()
					return nil
				}
				if mode == "denied" {
					params.Set("error", "access_denied")
				}
				resp, err := http.Get(callback + "?" + params.Encode())
				if err != nil {
					return err
				}
				resp.Body.Close()
				return nil
			}
			transport := roundTrip(func(req *http.Request) (*http.Response, error) {
				body := ""
				status := 200
				switch req.URL.String() {
				case issuer + "/token":
					sum := sha256.Sum256([]byte(req.FormValue("code_verifier")))
					if mode == "denied" || req.FormValue("code") != "grant" || base64.RawURLEncoding.EncodeToString(sum[:]) != challenge {
						t.Fatal("授权校验失败")
					}
					body = `{"issued_tokens":[{"scope":"kilo-gateway:profile.read","access_token":"fixture"}]}`
					if mode == "scope" {
						body = strings.Replace(body, scope, "invalid", 1)
					}
				case gateway + "/api/v1/profile":
					if mode == "scope" || req.Header.Get("Authorization") != "Bearer fixture" {
						t.Fatal("授权范围错误")
					}
					body = `{"account":{"id":"demo"},"organization":{"id":"org"},"balance":{"credits":14.25}}`
					if mode == "redirect" {
						status = 302
					}
				default:
					t.Fatal("访问非授权服务")
				}
				return &http.Response{StatusCode: status, Header: http.Header{"Location": {"https://invalid.example"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
			})
			got, err := loginKilo(ctx, "https://example.invalid/client.json", open, transport)
			if mode != "ok" {
				if err == nil {
					t.Fatal(mode)
				}
				return
			}
			if err != nil || got.Plan != "" || got.Subject != "demo\x00org" || len(got.Pools) != 1 || *got.Pools[0].Remaining != 14.25 {
				t.Fatal(got, err)
			}
		})
	}
}
