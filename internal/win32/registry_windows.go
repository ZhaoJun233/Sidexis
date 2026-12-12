//go:build windows

package win32

import (
	"errors"
	"fmt"
	"net/url"
	"strings"

	"golang.org/x/sys/windows/registry"
)

const (
	// AutoStartRegistryPath 是 Windows 当前用户开机自启动注册表路径
	AutoStartRegistryPath = `Software\Microsoft\Windows\CurrentVersion\Run`
	// AutoStartValueName 是 Sidexis 在 Run 键下的注册表项名称
	AutoStartValueName = "Sidexis"

	// ProtocolScheme 是 Sidexis 自定义协议名（无需管理员权限注册于 HKCU）
	ProtocolScheme = "sidexis"
	// ProtocolRegistryRoot 是用户级自定义协议注册表根路径
	ProtocolRegistryRoot = `Software\Classes\sidexis`
)

// SetAutoStart 在 HKCU\...\Run 中写入或删除开机自启动项（仅影响当前用户，免管理员权限）
func SetAutoStart(enabled bool, exePath string) error {
	key, _, err := registry.CreateKey(registry.CURRENT_USER, AutoStartRegistryPath, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("打开开机自启注册表失败: %w", err)
	}
	defer key.Close()

	if !enabled {
		err = key.DeleteValue(AutoStartValueName)
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("移除开机自启注册表项失败: %w", err)
		}
		return nil
	}

	cleaned := strings.TrimSpace(exePath)
	if cleaned == "" {
		return errors.New("可执行文件路径为空，无法启用开机自启")
	}
	cmd := fmt.Sprintf(`"%s"`, cleaned)
	if err := key.SetStringValue(AutoStartValueName, cmd); err != nil {
		return fmt.Errorf("写入开机自启注册表项失败: %w", err)
	}
	return nil
}

// IsAutoStartEnabled 查询当前用户是否已注册 Sidexis 开机自启动
func IsAutoStartEnabled() (bool, error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, AutoStartRegistryPath, registry.QUERY_VALUE)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	defer key.Close()

	val, _, err := key.GetStringValue(AutoStartValueName)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	return strings.TrimSpace(val) != "", nil
}

// RegisterCustomProtocol 注册用户级 sidexis:// 协议处理器，使点击 Toast 通知可拉起并定位会话
func RegisterCustomProtocol(exePath string) error {
	cleaned := strings.TrimSpace(exePath)
	if cleaned == "" {
		return errors.New("可执行文件路径为空，无法注册自定义协议")
	}

	rootKey, _, err := registry.CreateKey(registry.CURRENT_USER, ProtocolRegistryRoot, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("创建自定义协议根键失败: %w", err)
	}
	defer rootKey.Close()

	if err := rootKey.SetStringValue("", "URL:Sidexis Session Protocol"); err != nil {
		return fmt.Errorf("写入协议描述失败: %w", err)
	}
	if err := rootKey.SetStringValue("URL Protocol", ""); err != nil {
		return fmt.Errorf("写入 URL Protocol 标记失败: %w", err)
	}

	cmdKey, _, err := registry.CreateKey(registry.CURRENT_USER, ProtocolRegistryRoot+`\shell\open\command`, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("创建自定义协议命令键失败: %w", err)
	}
	defer cmdKey.Close()

	openCmd := fmt.Sprintf(`"%s" "%%1"`, cleaned)
	if err := cmdKey.SetStringValue("", openCmd); err != nil {
		return fmt.Errorf("写入自定义协议启动命令失败: %w", err)
	}
	return nil
}

// BuildSessionProtocolURI 构造用于 Toast 通知点击定位的 sidexis://session/<id> 链接
func BuildSessionProtocolURI(sessionID string) string {
	id := strings.TrimSpace(sessionID)
	if id == "" {
		return ProtocolScheme + "://open"
	}
	return fmt.Sprintf("%s://session/%s", ProtocolScheme, url.PathEscape(id))
}

// ParseProtocolSessionID 从启动参数或自定义协议 URI 中解析目标会话 ID
func ParseProtocolSessionID(raw string) (string, bool) {
	trimmed := strings.Trim(strings.TrimSpace(raw), `"'`)
	if trimmed == "" {
		return "", false
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || !strings.EqualFold(parsed.Scheme, ProtocolScheme) {
		return "", false
	}

	host := strings.ToLower(strings.TrimSpace(parsed.Host))
	path := strings.Trim(parsed.Path, "/")

	switch host {
	case "session":
		if path == "" {
			return "", false
		}
		// 仅取第一段路径作为 sessionID，兼容末尾多余斜杠
		first := strings.SplitN(path, "/", 2)[0]
		if decoded, unescErr := url.PathUnescape(first); unescErr == nil && decoded != "" {
			return decoded, true
		}
		return first, first != ""
	default:
		if id := strings.TrimSpace(parsed.Query().Get("session")); id != "" {
			return id, true
		}
		return "", false
	}
}

// ExtractProtocolSessionIDFromArgs 从进程命令行参数列表中提取首个合法的 sidexis:// 会话 ID
func ExtractProtocolSessionIDFromArgs(args []string) (string, bool) {
	for _, arg := range args {
		if sid, ok := ParseProtocolSessionID(arg); ok {
			return sid, true
		}
	}
	return "", false
}
