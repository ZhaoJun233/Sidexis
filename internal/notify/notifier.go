package notify

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/domain"
	"github.com/ZhaoJun233/sidexis/internal/win32"
)

const (
	// windowsCreateNoWindow 对应 Win32 CREATE_NO_WINDOW，防止 PowerShell 闪烁黑框
	windowsCreateNoWindow = 0x08000000
	// defaultToastAppID 使用系统已注册的 PowerShell AUMID，免打包即可弹出 Win11 原生 Toast
	defaultToastAppID = `{1AC14E77-02E7-4E5D-B744-2EB1AE5198B7}\WindowsPowerShell\v1.0\powershell.exe`
	// defaultSendTimeout 单次 Toast 投递超时上限
	defaultSendTimeout = 8 * time.Second
)

// Sender 抽象原生 Toast 投递函数，方便单元测试注入桩实现
type Sender func(ctx context.Context, xmlPayload string) error

// Options 配置独立 Notifier goroutine 的行为与降级通道
type Options struct {
	IsDND       func() bool
	SendToast   Sender
	Fallback    func(title, body string) error
	SendTimeout time.Duration
}

// Notifier 在独立 goroutine 中接收 Hub 告警，受 DND 门控并发送 Win11 原生 Toast（失败降级托盘气泡）
type Notifier struct {
	isDND       func() bool
	sendToast   Sender
	fallback    func(title, body string) error
	sendTimeout time.Duration
}

// New 创建通知投递器
func New(opts Options) *Notifier {
	if opts.SendToast == nil {
		opts.SendToast = SendWindowsToast
	}
	if opts.SendTimeout <= 0 {
		opts.SendTimeout = defaultSendTimeout
	}
	return &Notifier{
		isDND:       opts.IsDND,
		sendToast:   opts.SendToast,
		fallback:    opts.Fallback,
		sendTimeout: opts.SendTimeout,
	}
}

// Run 消费来自 State Hub 的告警通道直至上下文取消
func (n *Notifier) Run(ctx context.Context, alerts <-chan domain.AlertEvent) {
	for {
		select {
		case <-ctx.Done():
			return
		case alert, ok := <-alerts:
			if !ok {
				return
			}
			n.Deliver(ctx, alert)
		}
	}
}

// Deliver 按 DND 门控投递单条告警：优先 Win11 原生 Toast，失败时自动降级托盘气泡
func (n *Notifier) Deliver(ctx context.Context, alert domain.AlertEvent) {
	if n.isDND != nil && n.isDND() {
		return
	}

	launchURI := win32.BuildSessionProtocolURI(alert.SessionID)
	payload := BuildToastXML(alert.Title, alert.Body, launchURI)

	sendCtx, cancel := context.WithTimeout(ctx, n.sendTimeout)
	defer cancel()

	if err := n.sendToast(sendCtx, payload); err != nil {
		if n.fallback != nil && ctx.Err() == nil {
			_ = n.fallback(alert.Title, alert.Body)
		}
	}
}

// EscapeXML 对任意通知标题、正文或 URI 执行严格 XML 转义，防止日志内容破坏模板或注入标签
func EscapeXML(raw string) string {
	var buf bytes.Buffer
	_ = xml.EscapeText(&buf, []byte(raw))
	return buf.String()
}

// BuildToastXML 构造带 sidexis:// 协议拉起能力的 Windows 11 Toast XML
func BuildToastXML(title, body, launchURI string) string {
	cleanTitle := truncateRunes(strings.TrimSpace(title), 120)
	if cleanTitle == "" {
		cleanTitle = "Sidexis 提醒"
	}
	cleanBody := truncateRunes(strings.TrimSpace(body), 240)
	cleanURI := strings.TrimSpace(launchURI)
	if cleanURI == "" {
		cleanURI = win32.ProtocolScheme + "://open"
	}

	return fmt.Sprintf(
		`<toast activationType="protocol" launch="%s"><visual><binding template="ToastGeneric"><text>%s</text><text>%s</text></binding></visual></toast>`,
		EscapeXML(cleanURI),
		EscapeXML(cleanTitle),
		EscapeXML(cleanBody),
	)
}

// SendWindowsToast 通过隐藏无窗 PowerShell 进程发送 Windows 11 原生 Toast，正文仅经环境变量传入
func SendWindowsToast(ctx context.Context, xmlPayload string) error {
	// 固定脚本绝不拼接任何用户输入或日志文本，全部内容通过环境变量读取
	const psScript = `
$ErrorActionPreference = 'Stop'
[void][Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime]
[void][Windows.Data.Xml.Dom.XmlDocument, Windows.Data.Xml.Dom.XmlDocument, ContentType = WindowsRuntime]
$xml = New-Object Windows.Data.Xml.Dom.XmlDocument
$xml.LoadXml($env:SIDEXIS_TOAST_XML)
$toast = [Windows.UI.Notifications.ToastNotification]::new($xml)
$notifier = [Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier($env:SIDEXIS_TOAST_APPID)
$notifier.Show($toast)
`
	cmd := exec.CommandContext(ctx, "powershell.exe",
		"-NoProfile",
		"-NonInteractive",
		"-WindowStyle", "Hidden",
		"-Command", psScript,
	)
	cmd.Env = append(os.Environ(),
		"SIDEXIS_TOAST_XML="+xmlPayload,
		"SIDEXIS_TOAST_APPID="+defaultToastAppID,
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: windowsCreateNoWindow,
	}

	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("发送 Windows Toast 失败: %w (%s)", err, strings.TrimSpace(string(output)))
	}
	return nil
}

func truncateRunes(s string, maxLen int) string {
	r := []rune(s)
	if len(r) <= maxLen {
		return s
	}
	return string(r[:maxLen]) + "…"
}
