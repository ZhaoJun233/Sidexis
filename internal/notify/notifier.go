package notify

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"log"
	"strings"
	"sync/atomic"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/domain"
	"github.com/ZhaoJun233/sidexis/internal/win32"
)

const (
	// defaultSendTimeout 单次 Toast 投递超时上限
	defaultSendTimeout = 8 * time.Second
)

// Sender 抽象原生 Toast 投递函数，方便单元测试注入桩实现
type Sender func(ctx context.Context, xmlPayload string) error

// Options 配置独立 Notifier goroutine 的行为与降级通道
type Options struct {
	IsDND       func() bool
	IsPrivate   func() bool
	SendToast   Sender
	Fallback    func(title, body string) error
	SendTimeout time.Duration
}

// Notifier 在独立 goroutine 中接收 Hub 告警，受 DND 门控并发送 Win11 原生 Toast（失败降级托盘气泡）
type Notifier struct {
	generation  atomic.Uint64
	isDND       func() bool
	isPrivate   func() bool
	sendToast   Sender
	fallback    func(title, body string) error
	sendTimeout time.Duration
}

// New 创建通知投递器
func New(opts Options) *Notifier {
	if opts.SendTimeout <= 0 {
		opts.SendTimeout = defaultSendTimeout
	}
	return &Notifier{
		isDND:       opts.IsDND,
		isPrivate:   opts.IsPrivate,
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

// DiscardPending 使在途降级失效并清空旧告警。
func (n *Notifier) DiscardPending(alerts <-chan domain.AlertEvent) {
	n.generation.Add(1)
	for {
		select {
		case _, ok := <-alerts:
			if !ok {
				return
			}
		default:
			return
		}
	}
}

func (n *Notifier) muted(ctx context.Context, generation uint64) bool {
	dnd := n.isDND != nil && n.isDND()
	private := n.isPrivate != nil && n.isPrivate()
	return ctx.Err() != nil || dnd || private || generation != n.generation.Load()
}

// Deliver 在原生和降级投递前分别检查静音、隐私与代次。
func (n *Notifier) Deliver(ctx context.Context, alert domain.AlertEvent) {
	generation := n.generation.Load()

	launchURI := win32.BuildSessionProtocolURI(alert.SessionID)
	payload := BuildToastXML(alert.Title, alert.Body, launchURI)

	sendCtx, cancel := context.WithTimeout(ctx, n.sendTimeout)
	defer cancel()

	if n.muted(ctx, generation) {
		return
	}
	if n.sendToast == nil || n.sendToast(sendCtx, payload) != nil {
		if n.fallback != nil && !n.muted(ctx, generation) {
			if err := n.fallback(alert.Title, alert.Body); err != nil {
				log.Print("托盘通知投递失败")
			}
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

func truncateRunes(s string, maxLen int) string {
	r := []rune(s)
	if len(r) <= maxLen {
		return s
	}
	return string(r[:maxLen]) + "…"
}
