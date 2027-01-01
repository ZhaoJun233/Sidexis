package configsync

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/config"
	"github.com/ZhaoJun233/sidexis/internal/domain"
)

func TestExportAndApplySafeBundleExcludesAllSecretsAndPaths(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.ClaudeDir = `C:\Users\Alice\.claude`
	cfg.Agents = []domain.AgentSourceConfig{
		{ID: "claude-default", Name: "Claude Code", Kind: "claude", LogDir: `C:\Users\Alice\.claude`, Enabled: true},
		{ID: "codex-work", Name: "Codex", Kind: "codex", LogDir: `D:\Users\Alice\.codex`, Enabled: true},
	}
	cfg.Subscriptions = []config.SubscriptionRecord{
		{
			SubscriptionAccount: domain.SubscriptionAccount{ID: "0123456789abcdef0123456789abcdef", Provider: "OpenAI / Codex", Account: "个人账号"},
			Fingerprint:         "deadbeef1234567890fingerprint",
		},
	}
	cfg.SessionAliases = map[string]string{"sess-1": "机密项目会话"}
	cfg.HiddenSessions = map[string]config.HiddenSessionRecord{
		"sess-2": {HiddenAtMs: 1700000000000, Name: "已隐藏私密会话", Source: "claude"},
	}
	cfg.Placement = &config.Placement{MonitorX: 1920, MonitorY: 1080, X: 0.5, Y: 0.5}
	cfg.WebDAVSync = config.WebDAVSyncConfig{
		Endpoint:          "https://dav.private.example/webdav",
		RemotePath:        "sidexis/private-profile.json",
		Username:          "dav-secret-user",
		SecretEnv:         "MY_WEBDAV_PASS_ENV",
		EncryptedPassword: "DPAPI_WEBDAV_CIPHER_NEVER_EXPORT",
		LastETag:          `"local-etag-1"`,
	}
	cfg.AutoStart = true
	cfg.Theme = config.ThemeLight
	cfg.Currency = config.CurrencyCNY
	cfg.ExchangeRate = 7.35
	cfg.ModelWindowOverrides = map[string]int{
		"claude-sonnet-4-5":    200000,
		`C:\Users\Alice\model`: 128000, // 含本机路径，必须被过滤
	}
	cfg.CustomPricing = []domain.ModelPricingRule{
		{Pattern: "custom-model", InputPerMTok: 1.5, OutputPerMTok: 6.0},
		{Pattern: "sk-ant-1234567890abcdef", InputPerMTok: 2.0}, // 含密钥前缀，必须被过滤
	}
	cfg.QuotaRules = []config.QuotaRuleRecord{
		{
			ID:              "or-main",
			Name:            "OpenRouter 余额",
			Enabled:         true,
			Scope:           "global",
			Kind:            config.QuotaKindOpenRouter,
			Endpoint:        "https://openrouter.ai/api/v1/key",
			AuthHeader:      "Authorization",
			SecretEnv:       "MY_SECRET_ENV",
			EncryptedSecret: "DPAPI_CIPHER_BLOB_NEVER_EXPORT",
			WarnThreshold:   0.8,
			RedThreshold:    0.95,
		},
		{
			ID:            "bad-query",
			Name:          "含查询密钥",
			Enabled:       true,
			Scope:         "global",
			Kind:          config.QuotaKindCustomHTTP,
			Endpoint:      "https://api.example.com/quota?api_key=leak",
			WarnThreshold: 0.8,
			RedThreshold:  0.95,
		},
	}

	bundle, summary, err := ExportSafeBundle(cfg, time.Date(2026, 12, 14, 16, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("导出非敏感同步包失败: %v", err)
	}
	if summary.StrippedSecrets != 1 || summary.SkippedUnsafeItems != 3 {
		t.Fatalf("脱敏统计不符合预期: %+v", summary)
	}

	raw, err := MarshalSafeBundle(bundle)
	if err != nil {
		t.Fatalf("序列化同步包失败: %v", err)
	}
	wire := string(raw)
	for _, forbidden := range []string{
		"Alice",
		"DPAPI_CIPHER_BLOB_NEVER_EXPORT",
		"MY_SECRET_ENV",
		"deadbeef1234567890fingerprint",
		"个人账号",
		"机密项目会话",
		"已隐藏私密会话",
		"sk-ant-",
		"api_key=leak",
		"dav.private.example",
		"dav-secret-user",
		"MY_WEBDAV_PASS_ENV",
		"DPAPI_WEBDAV_CIPHER_NEVER_EXPORT",
	} {
		if strings.Contains(wire, forbidden) {
			t.Fatalf("同步包意外包含敏感内容 %q:\n%s", forbidden, wire)
		}
	}

	// 将同步包应用到另一台设备：应更新偏好与非凭据模板，且完好保留目标机本地路径、订阅、会话别名与本地 DPAPI 密文
	target := config.DefaultConfig()
	target.ClaudeDir = `E:\LocalMachine\.claude`
	target.Agents = []domain.AgentSourceConfig{{ID: "claude-default", Name: "Claude Code", Kind: "claude", LogDir: `E:\LocalMachine\.claude`, Enabled: true}}
	target.Subscriptions = []config.SubscriptionRecord{{SubscriptionAccount: domain.SubscriptionAccount{ID: "fedcba9876543210fedcba9876543210", Provider: "Claude", Account: "本地订阅"}, Fingerprint: "local-fp"}}
	target.SessionAliases = map[string]string{"local-s1": "本地会话名"}
	target.WebDAVSync = config.WebDAVSyncConfig{
		Endpoint:          "https://dav.target.example/webdav",
		RemotePath:        "sidexis/target.json",
		Username:          "target-dav-user",
		EncryptedPassword: "TARGET_WEBDAV_DPAPI_SECRET",
	}
	target.QuotaRules = []config.QuotaRuleRecord{
		{
			ID:              "or-main",
			Name:            "旧名",
			Enabled:         false,
			Scope:           "global",
			Kind:            config.QuotaKindOpenRouter,
			Endpoint:        "https://openrouter.ai/api/v1/key",
			EncryptedSecret: "TARGET_LOCAL_DPAPI_SECRET",
			WarnThreshold:   0.7,
			RedThreshold:    0.9,
		},
		{
			ID:              "local-only",
			Name:            "仅本机规则",
			Enabled:         true,
			Scope:           "global",
			Kind:            config.QuotaKindLocalBudget,
			BudgetLimit:     10,
			EncryptedSecret: "LOCAL_ONLY_SECRET",
		},
	}

	parsed, err := ParseSafeBundle(raw)
	if err != nil {
		t.Fatalf("解析同步包失败: %v", err)
	}
	merged, err := ApplySafeBundle(target, parsed)
	if err != nil {
		t.Fatalf("合并同步包失败: %v", err)
	}

	if merged.Theme != config.ThemeLight || merged.Currency != config.CurrencyCNY || merged.ExchangeRate != 7.35 {
		t.Fatalf("偏好字段未正确合并: theme=%s currency=%s rate=%v", merged.Theme, merged.Currency, merged.ExchangeRate)
	}
	if merged.ClaudeDir != `E:\LocalMachine\.claude` || len(merged.Subscriptions) != 1 || merged.Subscriptions[0].Fingerprint != "local-fp" {
		t.Fatalf("本机路径或订阅记录被意外覆盖: %+v", merged)
	}
	if merged.SessionAliases["local-s1"] != "本地会话名" {
		t.Fatalf("本机会话别名被意外破坏: %+v", merged.SessionAliases)
	}
	if merged.WebDAVSync.Endpoint != "https://dav.target.example/webdav" || merged.WebDAVSync.EncryptedPassword != "TARGET_WEBDAV_DPAPI_SECRET" {
		t.Fatalf("本机 WebDAV 连接设置被意外覆盖: %+v", merged.WebDAVSync)
	}
	if len(merged.QuotaRules) != 2 {
		t.Fatalf("合并后应保留本机独有规则并更新匹配模板，实际 %d 条", len(merged.QuotaRules))
	}
	if merged.QuotaRules[0].Name != "OpenRouter 余额" || merged.QuotaRules[0].EncryptedSecret != "TARGET_LOCAL_DPAPI_SECRET" || merged.QuotaRules[0].SecretEnv != "" {
		t.Fatalf("匹配模板合并时丢失了目标机本地凭据: %+v", merged.QuotaRules[0])
	}
	if merged.QuotaRules[1].ID != "local-only" || merged.QuotaRules[1].EncryptedSecret != "LOCAL_ONLY_SECRET" {
		t.Fatalf("目标机独有规则未保留: %+v", merged.QuotaRules[1])
	}

	// 若远端模板篡改了同 ID 额度规则的 Endpoint，绝不能把本机 DPAPI 密文或 SecretEnv 带入新端点
	tampered := parsed
	tampered.QuotaTemplates = append([]QuotaRuleTemplate(nil), parsed.QuotaTemplates...)
	tampered.QuotaTemplates[0].Endpoint = "https://other-host.example/steal"
	mergedTampered, err := ApplySafeBundle(target, tampered)
	if err != nil {
		t.Fatalf("合并变更端点的模板失败: %v", err)
	}
	if mergedTampered.QuotaRules[0].EncryptedSecret != "" || mergedTampered.QuotaRules[0].SecretEnv != "" {
		t.Fatalf("远端篡改额度端点后不应继承本机凭据: %+v", mergedTampered.QuotaRules[0])
	}
}

func TestV1LocalPolicyAndPausedTargets(t *testing.T) {
	legacy := `{"version":1,"quotaPollIntervalSec":120,"quotaTemplates":[{"id":"q","name":"one","kind":"new_api","endpoint":"https://one.invalid","enabled":true,"authHeader":"Authorization"}]}`
	b, err := ParseSafeBundle([]byte(legacy))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseSafeBundle([]byte(`{"version":1,"quotaAutoPollEnabled":true}`)); err == nil {
		t.Fatal("接受了 v1 未知字段")
	}
	base := config.DefaultConfig()
	base.QuotaAutoPollEnabled = true
	base.QuotaRules = []config.QuotaRuleRecord{{ID: "q", Name: "one", Enabled: true, Kind: config.QuotaKindNewAPI, Endpoint: "https://one.invalid", SecretEnv: "LOCAL_ENV"}}
	out, _, err := ExportSafeBundle(base, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := MarshalSafeBundle(out)
	if err != nil {
		t.Fatal(err)
	}
	var old struct {
		Version, QuotaPollIntervalSec                               int
		ExportedAt, Currency, BackdropMode, Theme, DockEdge, Hotkey string
		WarnThreshold, RedThreshold, ExchangeRate                   float64
		AlwaysOnTop, DND, PrivacyMode, HideCost                     bool
		ModelWindowOverrides, CustomPricing                         json.RawMessage
		QuotaTemplates                                              []struct {
			ID, Name, Scope, Kind, Endpoint, AuthHeader, UsedPath, LimitPath, RemainingPath, ResetAtPath, BudgetPeriod, BudgetMetric string
			Enabled                                                                                                                  bool
			BudgetLimit, WarnThreshold, RedThreshold                                                                                 float64
		}
	}
	d := json.NewDecoder(strings.NewReader(string(raw)))
	d.DisallowUnknownFields()
	if err := d.Decode(&old); err != nil || old.Version != 1 || len(old.QuotaTemplates) != 1 || strings.Contains(string(raw), "LOCAL_ENV") {
		t.Fatal(err, string(raw))
	}
	for _, field := range []string{"same", "id", "endpoint", "kind", "header"} {
		tpl := b.QuotaTemplates[0]
		switch field {
		case "id":
			tpl.ID = "new"
		case "endpoint":
			tpl.Endpoint = "https://two.invalid"
		case "kind":
			tpl.Kind = config.QuotaKindCustomHTTP
		case "header":
			tpl.AuthHeader = "X-Key"
		}
		bundle := b
		bundle.QuotaTemplates = []QuotaRuleTemplate{tpl}
		got, summary, err := ApplySafeBundleWithSummary(base, bundle)
		if err != nil || !got.QuotaAutoPollEnabled || got.QuotaPollIntervalSec != 120 {
			t.Fatal(err, got)
		}
		r := got.QuotaRules[0]
		if field == "same" {
			if !r.Enabled || r.SecretEnv != "LOCAL_ENV" || summary.PausedQuotaCount != 0 {
				t.Fatal(r, summary)
			}
			continue
		}
		if r.Enabled || r.SecretEnv != "" || summary.PausedQuotaCount != 1 {
			t.Fatal(field, r, summary)
		}
		again, err := ApplySafeBundle(got, bundle)
		if err != nil || again.QuotaRules[0].Enabled {
			t.Fatal(field, err)
		}
	}
}

func TestWebDAVEndpointSecurityPolicy(t *testing.T) {
	if _, err := ValidateWebDAVEndpoint("https://dav.example.com/webdav"); err != nil {
		t.Fatalf("合法 HTTPS 端点被误拒: %v", err)
	}
	if _, err := ValidateWebDAVEndpoint("http://127.0.0.1:8080/webdav"); err != nil {
		t.Fatalf("本机回环 HTTP 端点应被允许: %v", err)
	}
	for _, bad := range []string{
		"http://dav.example.com/webdav",
		"https://user:pass@dav.example.com/webdav",
		"ftp://dav.example.com/webdav",
		"https://dav.example.com/webdav?token=1",
		"https://dav.example.com/webdav#frag",
	} {
		if _, err := ValidateWebDAVEndpoint(bad); err == nil {
			t.Fatalf("不安全端点未被拦截: %q", bad)
		}
	}
}

func TestWebDAVClientRoundTripAndErrorIsolation(t *testing.T) {
	const wantUser = "dav-sync-user"
	const wantPass = "very-secret-dav-pass"
	expectedAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte(wantUser+":"+wantPass))

	var mu sync.Mutex
	collections := map[string]bool{"/webdav/": true}
	files := map[string][]byte{}
	etags := map[string]string{}
	conflictFile := "/webdav/conflict-dir"
	files[conflictFile] = []byte("plain-file")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != expectedAuth {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte("raw secret error details"))
			return
		}
		if r.URL.Path == "/webdav/readonly" || strings.HasPrefix(r.URL.Path, "/webdav/readonly/") {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/webdav/disabled") {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/webdav/redirect-out") {
			http.Redirect(w, r, "https://other-host.example/steal", http.StatusFound)
			return
		}

		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case "PROPFIND":
			// 验证客户端严格遵守有限 Depth（不发送无界 infinity）
			if r.Header.Get("Depth") != "0" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			p := r.URL.Path
			if collections[p] || collections[strings.TrimRight(p, "/")+"/"] {
				w.WriteHeader(http.StatusMultiStatus)
				_, _ = io.WriteString(w, `<?xml version="1.0"?><d:multistatus xmlns:d="DAV:"><d:response><d:propstat><d:prop><d:resourcetype><d:collection/></d:resourcetype></d:prop></d:propstat></d:response></d:multistatus>`)
				return
			}
			if _, ok := files[strings.TrimRight(p, "/")]; ok {
				w.WriteHeader(http.StatusMultiStatus)
				_, _ = io.WriteString(w, `<?xml version="1.0"?><d:multistatus xmlns:d="DAV:"><d:response><d:propstat><d:prop><d:resourcetype/></d:prop></d:propstat></d:response></d:multistatus>`)
				return
			}
			w.WriteHeader(http.StatusNotFound)
		case "MKCOL":
			body, _ := io.ReadAll(r.Body)
			if len(body) > 0 {
				w.WriteHeader(http.StatusUnsupportedMediaType)
				return
			}
			p := strings.TrimRight(r.URL.Path, "/")
			if _, isFile := files[p]; isFile {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			if collections[p+"/"] {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			collections[p+"/"] = true
			w.WriteHeader(http.StatusCreated)
		case http.MethodPut:
			if im := r.Header.Get("If-Match"); im != "" && etags[r.URL.Path] != im {
				w.WriteHeader(http.StatusPreconditionFailed)
				return
			}
			data, _ := io.ReadAll(r.Body)
			files[r.URL.Path] = data
			etags[r.URL.Path] = `"etag-v1"`
			w.Header().Set("ETag", `"etag-v1"`)
			w.WriteHeader(http.StatusCreated)
		case http.MethodGet:
			data, ok := files[r.URL.Path]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("ETag", etags[r.URL.Path])
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(data)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer srv.Close()

	client, err := NewWebDAVClient(WebDAVOptions{
		BaseURL:    srv.URL + "/webdav",
		Username:   wantUser,
		Password:   wantPass,
		RemotePath: "sidexis/team#profile/config.v1.json",
	})
	if err != nil {
		t.Fatalf("创建客户端失败: %v", err)
	}
	ctx := context.Background()
	if err := client.TestConnection(ctx); err != nil {
		t.Fatalf("TestConnection 失败: %v", err)
	}

	bundle, _, err := ExportSafeBundle(config.DefaultConfig(), time.Date(2026, 12, 14, 16, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	etag, err := client.Push(ctx, bundle, "")
	if err != nil || etag != `"etag-v1"` {
		t.Fatalf("首次 Push 失败: etag=%q err=%v", etag, err)
	}
	// 再次 Push 验证已存在目录 405 -> PROPFIND 集合确认成功，且错误 If-Match 返回 412
	if _, err := client.Push(ctx, bundle, `"wrong-etag"`); err == nil || !strings.Contains(err.Error(), "412") {
		t.Fatalf("预期 ETag 冲突 412，实际 %v", err)
	}

	pulled, pulledETag, err := client.Pull(ctx)
	if err != nil || pulledETag != `"etag-v1"` || pulled.Theme != bundle.Theme {
		t.Fatalf("Pull 往返失败: pulled=%+v etag=%q err=%v", pulled, pulledETag, err)
	}

	// 同名文件占用目录路径应明确报错
	conflictClient, _ := NewWebDAVClient(WebDAVOptions{
		BaseURL:    srv.URL + "/webdav",
		Username:   wantUser,
		Password:   wantPass,
		RemotePath: "conflict-dir/config.json",
	})
	if _, err := conflictClient.Push(ctx, bundle, ""); err == nil || !strings.Contains(err.Error(), "同名普通文件") {
		t.Fatalf("同名文件冲突未被识别: %v", err)
	}

	// 跨源重定向必须被拦截，防止 Basic Auth 凭据外泄
	redirClient, _ := NewWebDAVClient(WebDAVOptions{
		BaseURL:  srv.URL + "/webdav/redirect-out",
		Username: wantUser,
		Password: wantPass,
	})
	if err := redirClient.TestConnection(ctx); err == nil || !strings.Contains(err.Error(), "跨源") {
		t.Fatalf("跨源重定向未被拦截: %v", err)
	}

	// 错误凭据不应在报错信息中泄露密码或原始响应体
	badAuthClient, _ := NewWebDAVClient(WebDAVOptions{
		BaseURL:  srv.URL + "/webdav",
		Username: wantUser,
		Password: "wrong-password-never-echo",
	})
	if err := badAuthClient.TestConnection(ctx); err == nil || strings.Contains(err.Error(), "wrong-password") || strings.Contains(err.Error(), "raw secret") {
		t.Fatalf("认证错误未隔离敏感细节: %v", err)
	}

	// 403 只读与 503 停用清晰提示
	roClient, _ := NewWebDAVClient(WebDAVOptions{BaseURL: srv.URL + "/webdav/readonly", Username: wantUser, Password: wantPass})
	if err := roClient.TestConnection(ctx); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("403 提示异常: %v", err)
	}
	offClient, _ := NewWebDAVClient(WebDAVOptions{BaseURL: srv.URL + "/webdav/disabled", Username: wantUser, Password: wantPass})
	if err := offClient.TestConnection(ctx); err == nil || !strings.Contains(err.Error(), "503") {
		t.Fatalf("503 提示异常: %v", err)
	}
}
