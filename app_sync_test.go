package main

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/ZhaoJun233/sidexis/internal/config"
	"github.com/ZhaoJun233/sidexis/internal/domain"
	"github.com/ZhaoJun233/sidexis/internal/win32"
)

type fakeWebDAVServer struct {
	srv         *httptest.Server
	mu          sync.Mutex
	collections map[string]bool
	files       map[string][]byte
	etags       map[string]string
	requests    int
}

func newFakeWebDAVServer(t *testing.T, expectedAuth string) *fakeWebDAVServer {
	t.Helper()
	fs := &fakeWebDAVServer{
		collections: map[string]bool{"/dav/": true},
		files:       map[string][]byte{},
		etags:       map[string]string{},
	}
	fs.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fs.mu.Lock()
		fs.requests++
		fs.mu.Unlock()

		if expectedAuth != "" && r.Header.Get("Authorization") != expectedAuth {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, "raw-unauthorized-secret")
			return
		}
		if strings.HasPrefix(r.URL.Path, "/dav/redirect-out") {
			http.Redirect(w, r, "https://other-host.example/leak", http.StatusFound)
			return
		}

		fs.mu.Lock()
		defer fs.mu.Unlock()
		switch r.Method {
		case "PROPFIND":
			if r.Header.Get("Depth") != "0" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			p := r.URL.Path
			if fs.collections[p] || fs.collections[strings.TrimRight(p, "/")+"/"] {
				w.WriteHeader(http.StatusMultiStatus)
				_, _ = io.WriteString(w, `<?xml version="1.0"?><d:multistatus xmlns:d="DAV:"><d:response><d:propstat><d:prop><d:resourcetype><d:collection/></d:resourcetype></d:prop></d:propstat></d:response></d:multistatus>`)
				return
			}
			w.WriteHeader(http.StatusNotFound)
		case "MKCOL":
			p := strings.TrimRight(r.URL.Path, "/")
			if fs.collections[p+"/"] {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			fs.collections[p+"/"] = true
			w.WriteHeader(http.StatusCreated)
		case http.MethodPut:
			body, _ := io.ReadAll(r.Body)
			fs.files[r.URL.Path] = body
			fs.etags[r.URL.Path] = `"etag-sync-1"`
			w.Header().Set("ETag", `"etag-sync-1"`)
			w.WriteHeader(http.StatusCreated)
		case http.MethodGet:
			data, ok := fs.files[r.URL.Path]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("ETag", fs.etags[r.URL.Path])
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(data)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	t.Cleanup(fs.srv.Close)
	return fs
}

func TestAppWebDAVSyncEndToEndDPAPIAndWhitelistMerge(t *testing.T) {
	const davUser = "sync-tester"
	const davPass = "super-secret-dav-pass-2026"
	expectedAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte(davUser+":"+davPass))
	srv := newFakeWebDAVServer(t, expectedAuth)

	// 设备 A：带有本机绝对路径、订阅指纹、会话别名、隐藏会话与 DPAPI 额度密文
	cfgA := config.DefaultConfig()
	cfgA.Agents = []domain.AgentSourceConfig{
		{ID: "claude-default", Name: "Claude Code", Kind: "claude", LogDir: `C:\Users\DeviceA\.claude`, Enabled: true},
	}
	cfgA.ClaudeDir = `C:\Users\DeviceA\.claude`
	cfgA.Subscriptions = []config.SubscriptionRecord{
		{
			SubscriptionAccount: domain.SubscriptionAccount{ID: "0123456789abcdef0123456789abcdef", Provider: "OpenAI / Codex", Account: "A机账号"},
			Fingerprint:         "fp-device-a-secret",
		},
	}
	cfgA.SessionAliases = map[string]string{"sess-a": "A机机密会话"}
	cfgA.HiddenSessions = map[string]config.HiddenSessionRecord{"hid-a": {HiddenAtMs: 1700000000000, Name: "A机隐藏"}}
	cfgA.Theme = config.ThemeLight
	cfgA.Currency = config.CurrencyCNY
	cfgA.ExchangeRate = 7.38
	cfgA.WarnThreshold = 0.62
	cfgA.RedThreshold = 0.84
	cfgA.ModelWindowOverrides = map[string]int{"claude-sonnet-4-5": 250000}
	cfgA.CustomPricing = []domain.ModelPricingRule{{Pattern: "my-custom-model", InputPerMTok: 1.2, OutputPerMTok: 4.8}}
	quotaCipherA, err := win32.ProtectString("quota-secret-device-a")
	if err != nil {
		t.Fatalf("DPAPI 加密测试额度凭据失败: %v", err)
	}
	cfgA.QuotaRules = []config.QuotaRuleRecord{
		{
			ID:              "or-shared",
			Name:            "OpenRouter 共享模板",
			Enabled:         true,
			Scope:           "global",
			Kind:            config.QuotaKindOpenRouter,
			Endpoint:        "https://openrouter.ai/api/v1/key",
			AuthHeader:      "Authorization",
			EncryptedSecret: quotaCipherA,
			WarnThreshold:   0.75,
			RedThreshold:    0.92,
		},
	}

	appA, cfgPathA := newTestAppWithHome(t, t.TempDir(), cfgA)

	// 1. 校验非回环 HTTP、嵌入凭据与保留环境变量均被拦截
	if _, err := appA.UpdateConfig(config.Patch{WebDAVSync: &config.WebDAVSyncPatch{Endpoint: "http://dav.example.com/dav"}}); err == nil {
		t.Fatal("预期拒绝非回环 HTTP WebDAV 端点")
	}
	if _, err := appA.UpdateConfig(config.Patch{WebDAVSync: &config.WebDAVSyncPatch{Endpoint: "https://u:p@dav.example.com/dav"}}); err == nil {
		t.Fatal("预期拒绝 URL 内嵌凭据")
	}
	if _, err := appA.UpdateConfig(config.Patch{WebDAVSync: &config.WebDAVSyncPatch{Endpoint: srv.srv.URL + "/dav", SecretEnv: "OPENAI_API_KEY"}}); err == nil {
		t.Fatal("预期拒绝复用 OPENAI_API_KEY 作为 WebDAV 环境变量")
	}

	// 2. 通过表单草稿直接测试连接（无需先保存）
	plain := davPass
	testRes, err := appA.TestWebDAVSync(config.WebDAVSyncPatch{
		Endpoint:      srv.srv.URL + "/dav",
		RemotePath:    "sidexis/team/profile.v1.json",
		Username:      davUser,
		PlainPassword: &plain,
	})
	if err != nil || testRes.Action != "test" {
		t.Fatalf("草稿测试连接失败: res=%+v err=%v", testRes, err)
	}

	// 3. 跨源重定向必须被拦截
	if _, err := appA.TestWebDAVSync(config.WebDAVSyncPatch{
		Endpoint:      srv.srv.URL + "/dav/redirect-out",
		Username:      davUser,
		PlainPassword: &plain,
	}); err == nil || !strings.Contains(err.Error(), "跨源") {
		t.Fatalf("跨源重定向未被拦截: %v", err)
	}

	// 4. 保存 WebDAV 配置：密码必须经 DPAPI 加密落盘，绝不明文落盘或回显前端
	savePass := davPass
	summaryA, err := appA.UpdateConfig(config.Patch{
		WebDAVSync: &config.WebDAVSyncPatch{
			Endpoint:      srv.srv.URL + "/dav",
			RemotePath:    "sidexis/team/profile.v1.json",
			Username:      davUser,
			PlainPassword: &savePass,
		},
	})
	if err != nil {
		t.Fatalf("保存 WebDAV 配置失败: %v", err)
	}
	if !summaryA.WebDAVSync.HasPassword {
		t.Fatalf("保存后摘要应标明 HasPassword=true: %+v", summaryA.WebDAVSync)
	}
	wireSummaryA, _ := json.Marshal(summaryA)
	if strings.Contains(string(wireSummaryA), davPass) || strings.Contains(string(wireSummaryA), "dpapi:") {
		t.Fatalf("前端配置摘要严禁包含明文或 DPAPI 密文: %s", string(wireSummaryA))
	}
	rawDiskA, err := os.ReadFile(cfgPathA)
	if err != nil {
		t.Fatalf("读取 A 机配置文件失败: %v", err)
	}
	if strings.Contains(string(rawDiskA), davPass) || !strings.Contains(string(rawDiskA), "dpapi:") {
		t.Fatalf("配置文件必须存储 DPAPI 密文且绝不含明文密码: %s", string(rawDiskA))
	}

	// 5. 使用已保存 DPAPI 密码上传脱敏配置
	pushRes, err := appA.PushWebDAVSync()
	if err != nil {
		t.Fatalf("PushWebDAVSync 失败: %v", err)
	}
	if pushRes.Action != "push" || pushRes.StrippedSecrets != 1 || pushRes.SyncedAtMs <= 0 {
		t.Fatalf("Push 返回结果异常: %+v", pushRes)
	}

	// 核验远端快照零本机路径、零凭据、零订阅指纹、零 WebDAV 连接信息
	srv.mu.Lock()
	remoteWire := string(srv.files["/dav/sidexis/team/profile.v1.json"])
	srv.mu.Unlock()
	for _, forbidden := range []string{
		"DeviceA",
		"fp-device-a-secret",
		"A机账号",
		"A机机密会话",
		"A机隐藏",
		"quota-secret-device-a",
		quotaCipherA,
		davUser,
		davPass,
		"dpapi:",
	} {
		if strings.Contains(remoteWire, forbidden) {
			t.Fatalf("远端同步包意外包含敏感内容 %q:\n%s", forbidden, remoteWire)
		}
	}

	// 6. 设备 B：改用环境变量引用连接同一 WebDAV，拉取并合并配置
	cfgB := config.DefaultConfig()
	cfgB.ClaudeDir = `D:\LocalB\.claude`
	cfgB.Agents = []domain.AgentSourceConfig{
		{ID: "claude-default", Name: "B机 Claude", Kind: "claude", LogDir: `D:\LocalB\.claude`, Enabled: true},
	}
	cfgB.Subscriptions = []config.SubscriptionRecord{
		{
			SubscriptionAccount: domain.SubscriptionAccount{ID: "fedcba9876543210fedcba9876543210", Provider: "Claude", Account: "B机订阅"},
			Fingerprint:         "fp-device-b-local",
		},
	}
	cfgB.SessionAliases = map[string]string{"sess-b": "B机本地别名"}
	quotaCipherB, err := win32.ProtectString("quota-secret-device-b")
	if err != nil {
		t.Fatalf("DPAPI 加密 B 机额度凭据失败: %v", err)
	}
	cfgB.QuotaRules = []config.QuotaRuleRecord{
		{
			ID:              "or-shared",
			Name:            "旧本地名",
			Enabled:         false,
			Scope:           "global",
			Kind:            config.QuotaKindOpenRouter,
			Endpoint:        "https://openrouter.ai/api/v1/key",
			AuthHeader:      "Authorization",
			EncryptedSecret: quotaCipherB,
			WarnThreshold:   0.8,
			RedThreshold:    0.95,
		},
	}
	appB, cfgPathB := newTestAppWithHome(t, t.TempDir(), cfgB)
	appB.envLookup = func(k string) string {
		if k == "SIDEXIS_DAV_PASS" {
			return davPass
		}
		return ""
	}
	if _, err := appB.UpdateConfig(config.Patch{
		WebDAVSync: &config.WebDAVSyncPatch{
			Endpoint:   srv.srv.URL + "/dav",
			RemotePath: "sidexis/team/profile.v1.json",
			Username:   davUser,
			SecretEnv:  "${SIDEXIS_DAV_PASS}",
		},
	}); err != nil {
		t.Fatalf("B 机保存环境变量 WebDAV 配置失败: %v", err)
	}

	pullRes, err := appB.PullWebDAVSync()
	if err != nil {
		t.Fatalf("PullWebDAVSync 失败: %v", err)
	}
	if pullRes.Action != "pull" || pullRes.MergedQuotaCount != 1 || pullRes.MergedPricingCount != 1 || pullRes.MergedWindowCount != 1 {
		t.Fatalf("Pull 返回统计不符合预期: %+v", pullRes)
	}

	// 验证 B 机已原子落盘：白名单偏好已更新，本机路径、订阅、别名、WebDAV 配置与 B 机 DPAPI 密文均完好保留
	persistedB, recovered, err := config.Load(cfgPathB)
	if err != nil || recovered {
		t.Fatalf("读取 B 机落盘配置失败: err=%v recovered=%v", err, recovered)
	}
	if persistedB.Theme != config.ThemeLight || persistedB.Currency != config.CurrencyCNY || persistedB.ExchangeRate != 7.38 {
		t.Fatalf("B 机偏好未合并: theme=%s currency=%s rate=%v", persistedB.Theme, persistedB.Currency, persistedB.ExchangeRate)
	}
	if persistedB.ClaudeDir != `D:\LocalB\.claude` || len(persistedB.Agents) != 1 || persistedB.Agents[0].LogDir != `D:\LocalB\.claude` {
		t.Fatalf("B 机本地路径被意外覆盖: %+v", persistedB.Agents)
	}
	if len(persistedB.Subscriptions) != 1 || persistedB.Subscriptions[0].Fingerprint != "fp-device-b-local" {
		t.Fatalf("B 机订阅记录被意外覆盖: %+v", persistedB.Subscriptions)
	}
	if persistedB.SessionAliases["sess-b"] != "B机本地别名" {
		t.Fatalf("B 机会话别名被意外覆盖: %+v", persistedB.SessionAliases)
	}
	if len(persistedB.QuotaRules) != 1 || persistedB.QuotaRules[0].Name != "OpenRouter 共享模板" || persistedB.QuotaRules[0].EncryptedSecret != quotaCipherB {
		t.Fatalf("B 机额度模板合并异常或丢失本机 DPAPI 密文: %+v", persistedB.QuotaRules)
	}
	if persistedB.WebDAVSync.SecretEnv != "${SIDEXIS_DAV_PASS}" || persistedB.WebDAVSync.LastSyncAction != "pull" {
		t.Fatalf("B 机 WebDAV 同步记录异常: %+v", persistedB.WebDAVSync)
	}

	appB.mu.Lock()
	appB.cfg.QuotaRules = nil
	appB.mu.Unlock()
	paused, err := appB.PullWebDAVSync()
	if err != nil || paused.PausedQuotaCount != 1 || !strings.Contains(paused.Message, "暂停") || appB.GetSnapshot().Config.QuotaRules[0].Enabled {
		t.Fatal("新增规则未暂停或反馈有误", paused, err)
	}

	// 7. 变更 WebDAV 端点时不得把旧 DPAPI 密文带到新端点
	summaryChanged, err := appA.UpdateConfig(config.Patch{
		WebDAVSync: &config.WebDAVSyncPatch{
			Endpoint: srv.srv.URL + "/dav-new",
			Username: davUser,
		},
	})
	if err != nil {
		t.Fatalf("变更 WebDAV 端点失败: %v", err)
	}
	if summaryChanged.WebDAVSync.HasPassword {
		t.Fatalf("变更端点未提供新密码时不得沿用旧 DPAPI 密文: %+v", summaryChanged.WebDAVSync)
	}
}

func TestAppWebDAVSyncPrivacyProtectionAndNoRedactedWriteback(t *testing.T) {
	srv := newFakeWebDAVServer(t, "")
	initCfg := config.DefaultConfig()
	initCfg.Agents = []domain.AgentSourceConfig{}
	app, cfgPath := newTestAppWithHome(t, t.TempDir(), initCfg)

	secretPass := "private-dav-secret"
	if _, err := app.UpdateConfig(config.Patch{
		WebDAVSync: &config.WebDAVSyncPatch{
			Endpoint:      srv.srv.URL + "/dav",
			RemotePath:    "sidexis/private.json",
			Username:      "alice-private",
			PlainPassword: &secretPass,
		},
	}); err != nil {
		t.Fatalf("初始化 WebDAV 配置失败: %v", err)
	}

	// 开启隐私模式：快照与摘要中必须完整隐藏端点、路径、用户名，且禁止一切外部同步操作与修改
	privacyOn := true
	summary, err := app.UpdateConfig(config.Patch{PrivacyMode: &privacyOn})
	if err != nil {
		t.Fatalf("开启隐私模式失败: %v", err)
	}
	snap := app.GetSnapshot()
	wire, _ := json.Marshal([]any{summary, snap})
	for _, leak := range []string{srv.srv.URL, "alice-private", "sidexis/private.json", secretPass, "dpapi:"} {
		if strings.Contains(string(wire), leak) {
			t.Fatalf("隐私模式下快照或摘要泄露了 %q:\n%s", leak, string(wire))
		}
	}

	if _, err := app.TestWebDAVSync(config.WebDAVSyncPatch{}); err == nil || !strings.Contains(err.Error(), "隐私") {
		t.Fatalf("隐私模式下 TestWebDAVSync 应被禁用: %v", err)
	}
	if _, err := app.PushWebDAVSync(); err == nil || !strings.Contains(err.Error(), "隐私") {
		t.Fatalf("隐私模式下 PushWebDAVSync 应被禁用: %v", err)
	}
	if _, err := app.PullWebDAVSync(); err == nil || !strings.Contains(err.Error(), "隐私") {
		t.Fatalf("隐私模式下 PullWebDAVSync 应被禁用: %v", err)
	}
	if _, err := app.UpdateConfig(config.Patch{WebDAVSync: &config.WebDAVSyncPatch{Endpoint: srv.srv.URL + "/dav"}}); err == nil || !strings.Contains(err.Error(), "隐私") {
		t.Fatalf("隐私模式下修改 WebDAV 配置应被拒绝: %v", err)
	}

	// 确认整个隐私态期间未向 WebDAV 发出任何网络请求
	srv.mu.Lock()
	reqCount := srv.requests
	srv.mu.Unlock()
	if reqCount != 0 {
		t.Fatalf("隐私模式下不应发出任何 WebDAV 请求，实际 %d 次", reqCount)
	}

	// 关闭隐私模式后，尝试将脱敏占位符 [REDACTED] 回写也必须被拦截并保留原配置
	privacyOff := false
	if _, err := app.UpdateConfig(config.Patch{PrivacyMode: &privacyOff}); err != nil {
		t.Fatalf("关闭隐私模式失败: %v", err)
	}
	if _, err := app.UpdateConfig(config.Patch{
		WebDAVSync: &config.WebDAVSyncPatch{
			Endpoint: "[REDACTED]",
			Username: "[REDACTED]",
		},
	}); err == nil {
		t.Fatal("预期拦截 [REDACTED] 占位符回写")
	}

	loaded, recovered, err := config.Load(cfgPath)
	if err != nil || recovered {
		t.Fatalf("读取配置失败: err=%v recovered=%v", err, recovered)
	}
	if loaded.WebDAVSync.Endpoint != srv.srv.URL+"/dav" || loaded.WebDAVSync.Username != "alice-private" || loaded.WebDAVSync.EncryptedPassword == "" {
		t.Fatalf("隐私切换或拦截后原 WebDAV 配置受损: %+v", loaded.WebDAVSync)
	}
}
