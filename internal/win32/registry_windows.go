//go:build windows

package win32

import (
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/ZhaoJun233/sidexis/internal/domain"
	"unsafe"

	"golang.org/x/sys/windows"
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
	if !filepath.IsAbs(exePath) || strings.ContainsAny(exePath, `/"`) {
		return errors.New("无法确认当前程序路径")
	}
	key, _, err := registry.CreateKey(registry.CURRENT_USER, AutoStartRegistryPath, registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil {
		return fmt.Errorf("打开开机自启注册表失败: %w", err)
	}
	defer key.Close()

	return changeAutoStart(key, enabled, exePath)
}

type runKey interface {
	GetStringValue(string) (string, uint32, error)
	SetStringValue(string, string) error
	DeleteValue(string) error
}

func changeAutoStart(key runKey, enabled bool, exePath string) error {
	// 写入前重新核对，避免便携版覆盖安装版或删除后来变更的登记。
	state := readAutoStart(key, exePath)
	if state.ReadOnly() {
		return errors.New("启动项被其他程序占用或无法读取")
	}
	if enabled == (state == domain.AutoStartOwned) {
		return nil
	}
	if !enabled {
		err := key.DeleteValue(AutoStartValueName)
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("移除开机自启注册表项失败: %w", err)
		}
		return nil
	}

	cmd := fmt.Sprintf(`"%s"`, exePath)
	if err := key.SetStringValue(AutoStartValueName, cmd); err != nil {
		return fmt.Errorf("写入开机自启注册表项失败: %w", err)
	}
	return nil
}

// QueryAutoStart 只读对账，命令行含额外参数时不视为本程序所有。
func QueryAutoStart(exePath string) domain.AutoStartState {
	if exePath == "" {
		return domain.AutoStartUnreadable
	}
	key, err := registry.OpenKey(registry.CURRENT_USER, AutoStartRegistryPath, registry.QUERY_VALUE)
	if err != nil {
		return classifyAutoStart(exePath, "", err)
	}
	defer key.Close()
	return readAutoStart(key, exePath)
}
func readAutoStart(key runKey, exePath string) domain.AutoStartState {
	val, _, err := key.GetStringValue(AutoStartValueName)
	return classifyAutoStart(exePath, val, err)
}

var compareOrdinal = windows.NewLazySystemDLL("kernel32.dll").NewProc("CompareStringOrdinal")

// 与向导一致：仅接受 Windows 序数比较下的大小写差异，不使用语言学折叠。
func sameRunCommand(value, expected string) bool {
	a, err := windows.UTF16PtrFromString(value)
	if err != nil {
		return false
	}
	b, err := windows.UTF16PtrFromString(expected)
	if err != nil {
		return false
	}
	result, _, _ := compareOrdinal.Call(uintptr(unsafe.Pointer(a)), 0xffffffff, uintptr(unsafe.Pointer(b)), 0xffffffff, 1)
	return result == 2
}

func classifyAutoStart(exePath, val string, err error) domain.AutoStartState {
	if errors.Is(err, registry.ErrNotExist) {
		return domain.AutoStartAbsent
	}
	if err != nil || exePath == "" {
		return domain.AutoStartUnreadable
	}
	if val == "" {
		return domain.AutoStartAbsent
	}
	if filepath.IsAbs(exePath) && !strings.ContainsAny(exePath, `/"`) && sameRunCommand(val, `"`+exePath+`"`) {
		return domain.AutoStartOwned
	}
	return domain.AutoStartConflict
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
	switch host {
	case "session":
		// 在转义路径上取段，再解码一次，保留标识本身的斜杠和百分号。
		first, _, _ := strings.Cut(strings.Trim(parsed.EscapedPath(), "/"), "/")
		id, err := url.PathUnescape(first)
		return id, err == nil && id != ""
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
