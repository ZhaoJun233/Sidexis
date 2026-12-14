package main

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/config"
	"github.com/ZhaoJun233/sidexis/internal/configsync"
	"github.com/ZhaoJun233/sidexis/internal/domain"
	"github.com/ZhaoJun233/sidexis/internal/win32"
)

func (a *App) lookupEnv(key string) string {
	if a.envLookup != nil {
		return a.envLookup(key)
	}
	return os.Getenv(key)
}

func (a *App) encryptSecret(plain string) (string, error) {
	if a.protectSecret != nil {
		return a.protectSecret(plain)
	}
	return win32.ProtectString(plain)
}

func (a *App) decryptSecret(cipher string) (string, error) {
	if a.unprotectSecret != nil {
		return a.unprotectSecret(cipher)
	}
	return win32.UnprotectString(cipher)
}

// prepareWebDAVSyncPatch 在更新配置前校验隐私约束、端点 HTTPS 边界与远端路径，并用 DPAPI 加密明文密码
func (a *App) prepareWebDAVSyncPatch(patch *config.Patch, prevPrivacy bool) error {
	if patch.WebDAVSync == nil {
		return nil
	}
	private := prevPrivacy || (patch.PrivacyMode != nil && *patch.PrivacyMode)
	if private {
		patch.WebDAVSync.PlainPassword = nil
		return errors.New("隐私模式下禁止修改配置同步设置")
	}

	ws := *patch.WebDAVSync
	for _, field := range []string{ws.Endpoint, ws.RemotePath, ws.Username, ws.SecretEnv} {
		upper := strings.ToUpper(field)
		if strings.Contains(upper, "[REDACTED]") || strings.Contains(upper, "<USER>") || strings.Contains(upper, "<USER_HOME>") {
			return errors.New("禁止回写脱敏后的配置同步字段")
		}
	}

	ws.Endpoint = strings.TrimSpace(ws.Endpoint)
	ws.RemotePath = strings.TrimSpace(ws.RemotePath)
	ws.Username = strings.TrimSpace(ws.Username)
	ws.SecretEnv = strings.TrimSpace(ws.SecretEnv)
	ws.EncryptedPassword = ""

	if ws.Endpoint != "" {
		parsed, err := configsync.ValidateWebDAVEndpoint(ws.Endpoint)
		if err != nil {
			return err
		}
		ws.Endpoint = parsed.String()
	}
	if ws.RemotePath != "" {
		normPath, err := configsync.ValidateRemotePath(ws.RemotePath)
		if err != nil {
			return err
		}
		ws.RemotePath = normPath
	}
	if ws.SecretEnv != "" {
		if _, err := parseWebDAVSecretEnvName(ws.SecretEnv); err != nil {
			return err
		}
	}

	if ws.PlainPassword != nil {
		plain := *ws.PlainPassword
		ws.PlainPassword = nil
		if plain != "" && !ws.ClearPassword && ws.SecretEnv == "" && ws.Endpoint != "" {
			enc, err := a.encryptSecret(plain)
			if err != nil {
				return err
			}
			ws.EncryptedPassword = enc
		}
	}

	patch.WebDAVSync = &ws
	return nil
}

// TestWebDAVSync 使用当前表单草稿或已保存设置测试通用 WebDAV 连通性与权限（不落盘、不回显凭据）
func (a *App) TestWebDAVSync(draft config.WebDAVSyncPatch) (domain.WebDAVSyncResult, error) {
	a.mu.Lock()
	if a.closing || a.runCtx == nil {
		a.mu.Unlock()
		return domain.WebDAVSyncResult{}, errors.New("应用尚未就绪，请稍后重试")
	}
	if a.cfg.PrivacyMode {
		a.mu.Unlock()
		return domain.WebDAVSyncResult{}, errors.New("隐私模式下已禁用外部配置同步")
	}
	if a.syncBusy {
		a.mu.Unlock()
		return domain.WebDAVSyncResult{}, errors.New("已有配置同步任务正在执行，请稍候")
	}
	a.syncBusy = true
	a.wg.Add(1)
	saved := a.cfg.WebDAVSync
	runCtx := a.runCtx
	httpClient := a.syncHTTPClient
	a.mu.Unlock()

	defer func() {
		a.mu.Lock()
		a.syncBusy = false
		a.mu.Unlock()
		a.wg.Done()
	}()

	candidate := saved
	var plainOverride *string
	hasDraft := strings.TrimSpace(draft.Endpoint) != "" ||
		strings.TrimSpace(draft.RemotePath) != "" ||
		strings.TrimSpace(draft.Username) != "" ||
		strings.TrimSpace(draft.SecretEnv) != "" ||
		draft.PlainPassword != nil ||
		draft.ClearPassword
	if hasDraft {
		endpoint := strings.TrimSpace(draft.Endpoint)
		remotePath := strings.TrimSpace(draft.RemotePath)
		username := strings.TrimSpace(draft.Username)
		secretEnv := strings.TrimSpace(draft.SecretEnv)
		enc := ""
		if draft.PlainPassword != nil && *draft.PlainPassword != "" && !draft.ClearPassword && secretEnv == "" {
			plain := *draft.PlainPassword
			plainOverride = &plain
		} else if !draft.ClearPassword && secretEnv == "" && endpoint == saved.Endpoint && username == saved.Username && saved.SecretEnv == "" {
			// 仅在端点与用户名未变更时沿用既有 DPAPI 密文，绝不将旧密码带到新地址
			enc = saved.EncryptedPassword
		}
		candidate = config.WebDAVSyncConfig{
			Endpoint:          endpoint,
			RemotePath:        remotePath,
			Username:          username,
			SecretEnv:         secretEnv,
			EncryptedPassword: enc,
		}
	}

	client, normPath, err := a.buildWebDAVClient(candidate, plainOverride, httpClient)
	if err != nil {
		return domain.WebDAVSyncResult{}, err
	}
	if err := client.TestConnection(runCtx); err != nil {
		return domain.WebDAVSyncResult{}, err
	}
	return domain.WebDAVSyncResult{
		Action:     "test",
		RemotePath: normPath,
		Message:    "WebDAV 连接测试通过",
	}, nil
}

// PushWebDAVSync 按白名单导出非敏感偏好配置并上传到通用 WebDAV 远端（严禁上传路径、密钥、订阅与会话别名）
func (a *App) PushWebDAVSync() (domain.WebDAVSyncResult, error) {
	a.mu.Lock()
	if a.closing || a.runCtx == nil {
		a.mu.Unlock()
		return domain.WebDAVSyncResult{}, errors.New("应用尚未就绪，请稍后重试")
	}
	if a.cfg.PrivacyMode {
		a.mu.Unlock()
		return domain.WebDAVSyncResult{}, errors.New("隐私模式下已禁用外部配置同步")
	}
	if a.syncBusy {
		a.mu.Unlock()
		return domain.WebDAVSyncResult{}, errors.New("已有配置同步任务正在执行，请稍候")
	}
	a.syncBusy = true
	a.wg.Add(1)
	cfg := a.cfg.Clone()
	runCtx := a.runCtx
	httpClient := a.syncHTTPClient
	a.mu.Unlock()

	defer func() {
		a.mu.Lock()
		a.syncBusy = false
		a.mu.Unlock()
		a.wg.Done()
	}()

	client, normPath, err := a.buildWebDAVClient(cfg.WebDAVSync, nil, httpClient)
	if err != nil {
		return domain.WebDAVSyncResult{}, err
	}

	now := time.Now().UTC()
	bundle, summary, err := configsync.ExportSafeBundle(cfg, now)
	if err != nil {
		return domain.WebDAVSyncResult{}, err
	}
	etag, err := client.Push(runCtx, bundle, "")
	if err != nil {
		return domain.WebDAVSyncResult{}, err
	}

	syncedAtMs := now.UnixMilli()
	a.configMu.Lock()
	defer a.configMu.Unlock()

	a.mu.Lock()
	if a.closing || a.cfg.PrivacyMode {
		a.mu.Unlock()
		return domain.WebDAVSyncResult{}, errors.New("隐私模式已开启或应用正在退出")
	}
	next := a.cfg.Clone()
	cfgPath := a.cfgPath
	h := a.hub
	ctx := a.runCtx
	a.mu.Unlock()

	if next.WebDAVSync.Endpoint == cfg.WebDAVSync.Endpoint && next.WebDAVSync.RemotePath == cfg.WebDAVSync.RemotePath {
		next.WebDAVSync.LastETag = etag
		next.WebDAVSync.LastSyncAtMs = syncedAtMs
		next.WebDAVSync.LastSyncAction = "push"
		if cfgPath != "" {
			if saveErr := config.Save(cfgPath, next); saveErr != nil {
				return domain.WebDAVSyncResult{}, saveErr
			}
		}
		a.mu.Lock()
		a.cfg = next.Clone()
		a.mu.Unlock()
		if h != nil && ctx != nil {
			h.UpdateConfig(ctx, next)
		}
	}

	msg := "已上传脱敏偏好配置"
	if summary.StrippedSecrets > 0 || summary.SkippedUnsafeItems > 0 {
		msg = fmt.Sprintf("已上传脱敏配置（剥离 %d 项凭据，跳过 %d 项敏感或本机路径条目）", summary.StrippedSecrets, summary.SkippedUnsafeItems)
	}
	return domain.WebDAVSyncResult{
		Action:             "push",
		RemotePath:         normPath,
		SyncedAtMs:         syncedAtMs,
		StrippedSecrets:    summary.StrippedSecrets,
		SkippedUnsafeItems: summary.SkippedUnsafeItems,
		Message:            msg,
	}, nil
}

// PullWebDAVSync 从通用 WebDAV 拉取脱敏配置并严格按白名单合并入本机配置（原样保留路径、凭据、订阅与别名）
func (a *App) PullWebDAVSync() (domain.WebDAVSyncResult, error) {
	a.mu.Lock()
	if a.closing || a.runCtx == nil {
		a.mu.Unlock()
		return domain.WebDAVSyncResult{}, errors.New("应用尚未就绪，请稍后重试")
	}
	if a.cfg.PrivacyMode {
		a.mu.Unlock()
		return domain.WebDAVSyncResult{}, errors.New("隐私模式下已禁用外部配置同步")
	}
	if a.syncBusy {
		a.mu.Unlock()
		return domain.WebDAVSyncResult{}, errors.New("已有配置同步任务正在执行，请稍候")
	}
	a.syncBusy = true
	a.wg.Add(1)
	cfg := a.cfg.Clone()
	runCtx := a.runCtx
	httpClient := a.syncHTTPClient
	a.mu.Unlock()

	defer func() {
		a.mu.Lock()
		a.syncBusy = false
		a.mu.Unlock()
		a.wg.Done()
	}()

	client, normPath, err := a.buildWebDAVClient(cfg.WebDAVSync, nil, httpClient)
	if err != nil {
		return domain.WebDAVSyncResult{}, err
	}

	bundle, etag, err := client.Pull(runCtx)
	if err != nil {
		return domain.WebDAVSyncResult{}, err
	}

	now := time.Now().UTC()
	syncedAtMs := now.UnixMilli()

	a.configMu.Lock()
	defer a.configMu.Unlock()

	a.mu.Lock()
	if a.closing || a.cfg.PrivacyMode {
		a.mu.Unlock()
		return domain.WebDAVSyncResult{}, errors.New("隐私模式已开启或应用正在退出，已取消配置合并")
	}
	prev := a.cfg.Clone()
	trayHost := a.trayHost
	nativeEnabled := !a.disableNative
	cfgPath := a.cfgPath
	h := a.hub
	qMgr := a.quotaMgr
	ctx := a.runCtx
	rebind := a.rebind
	a.mu.Unlock()

	next, err := configsync.ApplySafeBundle(prev, bundle)
	if err != nil {
		return domain.WebDAVSyncResult{}, err
	}
	next.WebDAVSync.LastETag = etag
	next.WebDAVSync.LastSyncAtMs = syncedAtMs
	next.WebDAVSync.LastSyncAction = "pull"
	next.QuotaRevision++

	if rebind == nil && trayHost != nil {
		rebind = trayHost.RebindHotkey
	}
	hotkeyRebound := false
	if next.Hotkey != prev.Hotkey {
		_, _, normalized, parseErr := win32.ParseHotkey(next.Hotkey)
		if parseErr != nil {
			next.Hotkey = prev.Hotkey
		} else {
			next.Hotkey = normalized
			if nativeEnabled && next.Hotkey != prev.Hotkey {
				if rebind == nil || rebind(next.Hotkey) != nil {
					// 远端快捷键在当前机器不可注册时保留本机快捷键，避免阻塞其余偏好合并
					next.Hotkey = prev.Hotkey
				} else {
					hotkeyRebound = true
				}
			}
		}
	}

	if cfgPath != "" {
		if saveErr := config.Save(cfgPath, next); saveErr != nil {
			if hotkeyRebound && rebind != nil {
				_ = rebind(prev.Hotkey)
			}
			return domain.WebDAVSyncResult{}, saveErr
		}
	}

	a.mu.Lock()
	a.cfg = next.Clone()
	if a.loginCancel != nil && next.PrivacyMode {
		a.loginCancel()
	}
	drv := a.driver
	a.mu.Unlock()

	if h != nil && ctx != nil {
		h.UpdateConfig(ctx, next)
	}
	if qMgr != nil {
		qMgr.UpdateConfig(next)
	}
	if next.DockEdge != prev.DockEdge {
		a.applyWindowLayout()
	} else if next.AlwaysOnTop != prev.AlwaysOnTop && drv != nil {
		drv.SetAlwaysOnTop(next.AlwaysOnTop)
	}
	if trayHost != nil {
		trayHost.UpdateState(a.buildTrayState(next))
	}

	return domain.WebDAVSyncResult{
		Action:             "pull",
		RemotePath:         normPath,
		SyncedAtMs:         syncedAtMs,
		MergedQuotaCount:   len(bundle.QuotaTemplates),
		MergedPricingCount: len(bundle.CustomPricing),
		MergedWindowCount:  len(bundle.ModelWindowOverrides),
		Message:            "已拉取并合并非敏感偏好配置（保留本机路径、凭据、订阅与会话别名）",
	}, nil
}

func (a *App) buildWebDAVClient(ws config.WebDAVSyncConfig, plainOverride *string, httpClient *http.Client) (*configsync.WebDAVClient, string, error) {
	normPath, err := configsync.ValidateRemotePath(ws.RemotePath)
	if err != nil {
		return nil, "", err
	}
	password, err := a.resolveWebDAVPassword(ws, plainOverride)
	if err != nil {
		return nil, "", err
	}
	opts := configsync.WebDAVOptions{
		BaseURL:    ws.Endpoint,
		Username:   ws.Username,
		Password:   password,
		RemotePath: normPath,
		HTTPClient: httpClient,
	}
	client, err := configsync.NewWebDAVClient(opts)
	if err != nil {
		return nil, "", err
	}
	return client, normPath, nil
}

func (a *App) resolveWebDAVPassword(ws config.WebDAVSyncConfig, plainOverride *string) (string, error) {
	if plainOverride != nil && *plainOverride != "" {
		return *plainOverride, nil
	}
	if envSpec := strings.TrimSpace(ws.SecretEnv); envSpec != "" {
		envName, err := parseWebDAVSecretEnvName(envSpec)
		if err != nil {
			return "", err
		}
		val := strings.TrimSpace(a.lookupEnv(envName))
		if val == "" {
			return "", fmt.Errorf("未读取到 WebDAV 凭据环境变量 %s", envName)
		}
		return val, nil
	}
	if strings.TrimSpace(ws.EncryptedPassword) != "" {
		return a.decryptSecret(ws.EncryptedPassword)
	}
	return "", nil
}

func parseWebDAVSecretEnvName(spec string) (string, error) {
	name := strings.TrimSpace(spec)
	if strings.HasPrefix(name, "${") && strings.HasSuffix(name, "}") {
		name = strings.TrimSpace(name[2 : len(name)-1])
	}
	if name == "" || strings.ContainsAny(name, " \t\r\n=/\\") {
		return "", errors.New("WebDAV 环境变量名格式无效")
	}
	switch strings.ToUpper(name) {
	case "OPENAI_API_KEY", "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "GEMINI_API_KEY", "GOOGLE_API_KEY", "CODEX_API_KEY", "GITHUB_TOKEN", "GH_TOKEN":
		return "", errors.New("请使用 WebDAV 专属凭据环境变量，禁止复用 AI 或 GitHub 密钥")
	}
	return name, nil
}
