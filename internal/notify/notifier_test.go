package notify

import (
	"context"
	"encoding/xml"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ZhaoJun233/sidexis/internal/domain"
	"github.com/ZhaoJun233/sidexis/internal/win32"
)

func TestNoticeSessionRoundTrip(t *testing.T) {
	private := false
	var payload string
	n := New(Options{IsPrivate: func() bool { return private }, SendToast: func(_ context.Context, data string) error { payload = data; return nil }})
	for _, id := range []string{"group/child", "tag%20value", "项目 & <组>"} {
		private = false
		n.Deliver(t.Context(), domain.AlertEvent{SessionID: id})
		var toast struct {
			Launch string `xml:"launch,attr"`
		}
		if err := xml.Unmarshal([]byte(payload), &toast); err != nil {
			t.Fatal(err)
		}
		if got, ok := win32.ExtractProtocolSessionIDFromArgs([]string{"--mock", toast.Launch}); !ok || got != id {
			t.Fatal(id, got)
		}
		private, payload = true, ""
		n.Deliver(t.Context(), domain.AlertEvent{SessionID: id})
		if payload != "" {
			t.Fatal("隐私模式不应发送会话标识")
		}
	}
}

func TestPrivateNoticeBothPaths(t *testing.T) {
	var primary, fallback string
	n := New(Options{IsPrivate: func() bool { return true }, SendToast: func(_ context.Context, payload string) error { primary = payload; return errors.New("测试") }, Fallback: func(title, body string) error { fallback = title + body; return nil }})
	n.Deliver(context.Background(), domain.AlertEvent{Title: `C:\Users\Demo\notes`, Body: `Bearer abcdefgh12345678`})
	if primary != "" || fallback != "" {
		t.Fatal("隐私模式不得投递")
	}
}

func TestFallbackRechecksPrivacyAndGeneration(t *testing.T) {
	for _, mode := range []string{"privacy", "dnd", "generation"} {
		t.Run(mode, func(t *testing.T) {
			private, dnd := false, false
			alerts := make(chan domain.AlertEvent, 2)
			alerts <- domain.AlertEvent{}
			alerts <- domain.AlertEvent{}
			var n *Notifier
			n = New(Options{IsPrivate: func() bool { return private }, IsDND: func() bool { return dnd }, SendToast: func(context.Context, string) error {
				switch mode {
				case "privacy":
					private = true
				case "dnd":
					dnd = true
				default:
					n.DiscardPending(alerts)
				}
				return errors.New("模拟失败")
			}, Fallback: func(string, string) error { t.Fatal("切换后仍降级"); return nil }})
			n.Deliver(t.Context(), domain.AlertEvent{Body: "private@example.org"})
			if mode == "generation" && len(alerts) != 0 {
				t.Fatal("积压未清空")
			}
		})
	}
}

func TestBuildToastXMLEscapingAndValidity(t *testing.T) {
	// 构造含危险 XML 特殊字符和 PowerShell 注入字样的标题与正文
	title := `警告 <script> & "报价" '单引号'`
	body := `$(rm -rf /) & <text>注入尝试</text>`
	uri := `sidexis://session/sess-1&a=b`

	payload := BuildToastXML(title, body, uri)
	if strings.Contains(payload, "<script>") || strings.Contains(payload, "<text>注入尝试</text>") {
		t.Fatalf("Toast XML 未正确转义标签: %s", payload)
	}
	if !strings.Contains(payload, `activationType="protocol"`) {
		t.Fatalf("Toast XML 缺少协议拉起属性: %s", payload)
	}

	// 验证最终产出的 XML 结构完全合法可解析
	var parsed any
	if err := xml.Unmarshal([]byte(payload), &parsed); err != nil {
		t.Fatalf("Toast XML 无法通过标准 XML 解析校验: %v\nxml=%s", err, payload)
	}
}

func TestNotifierDNDAndFallbackBehavior(t *testing.T) {
	var dnd atomic.Bool
	dnd.Store(true)

	var toastCalls atomic.Int32
	var fallbackCalls atomic.Int32
	var mu sync.Mutex
	var lastFallbackTitle string
	var lastXML string

	n := New(Options{
		IsDND: func() bool { return dnd.Load() },
		SendToast: func(_ context.Context, xmlPayload string) error {
			toastCalls.Add(1)
			mu.Lock()
			lastXML = xmlPayload
			mu.Unlock()
			return errors.New("模拟 Toast 通道不可用")
		},
		Fallback: func(title, _ string) error {
			fallbackCalls.Add(1)
			mu.Lock()
			lastFallbackTitle = title
			mu.Unlock()
			return nil
		},
	})

	ctx, cancel := context.WithCancel(context.Background())
	alerts := make(chan domain.AlertEvent, 4)
	done := make(chan struct{})
	go func() {
		n.Run(ctx, alerts)
		close(done)
	}()

	// DND 开启时应静默丢弃告警，不调用 Toast 也不调用降级气泡
	alerts <- domain.AlertEvent{
		ID:        "a1",
		Kind:      domain.AlertRedline,
		SessionID: "sess-dnd",
		Title:     "勿扰下不应推送",
		Body:      "测试正文",
		Timestamp: time.Now(),
	}
	time.Sleep(50 * time.Millisecond)
	if toastCalls.Load() != 0 || fallbackCalls.Load() != 0 {
		t.Fatalf("勿扰模式下不应投递通知: toast=%d fallback=%d", toastCalls.Load(), fallbackCalls.Load())
	}

	// 关闭 DND 后应先尝试 Toast，失败后自动降级托盘气泡
	dnd.Store(false)
	alerts <- domain.AlertEvent{
		ID:        "a2",
		Kind:      domain.AlertError,
		SessionID: "sess-real",
		Title:     "会话报错",
		Body:      "429 限流",
		Timestamp: time.Now(),
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if fallbackCalls.Load() > 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	if toastCalls.Load() != 1 || fallbackCalls.Load() != 1 {
		t.Fatalf("Toast 失败后未正确降级托盘气泡: toast=%d fallback=%d", toastCalls.Load(), fallbackCalls.Load())
	}

	mu.Lock()
	gotTitle := lastFallbackTitle
	gotXML := lastXML
	mu.Unlock()

	if gotTitle != "会话报错" {
		t.Fatalf("降级气泡标题不匹配: %q", gotTitle)
	}
	if !strings.Contains(gotXML, "sidexis://session/sess-real") {
		t.Fatalf("Toast XML 未包含目标会话协议链接: %s", gotXML)
	}

	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("Notifier goroutine 未在 ctx 取消后及时退出")
	}
}
