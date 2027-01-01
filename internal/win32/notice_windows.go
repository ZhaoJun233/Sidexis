package win32

import (
	"context"
	"encoding/xml"
	"errors"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// 通知与托盘共用消息线程，窗口不依赖主界面是否可见。
type noticeRequest struct {
	ctx                  context.Context
	title, body, session string
	reply                chan error
}

type noticeWindow struct {
	style   NoticeStyle
	palette noticePalette
	host    *TrayHost
	hwnd    uintptr
	req     noticeRequest
	dpi     int
	icon    windows.Handle
	custom  bool
	ticks   int
}

var (
	noticeClass           = windows.StringToUTF16Ptr("SidexisNotice")
	registerNotice        sync.Once
	noticeErr             error
	noticeHosts           sync.Map
	procLayerAlpha        = user32Tray.NewProc("SetLayeredWindowAttributes")
	procTimer             = user32Tray.NewProc("SetTimer")
	procFill              = user32Tray.NewProc("FillRect")
	procText              = user32Tray.NewProc("DrawTextW")
	procBrush             = gdi32DLL.NewProc("CreateSolidBrush")
	procFont              = gdi32DLL.NewProc("CreateFontW")
	procSelect            = gdi32DLL.NewProc("SelectObject")
	procTextColor         = gdi32DLL.NewProc("SetTextColor")
	procNoticeComposition = user32Tray.NewProc("SetWindowCompositionAttribute")
	procInvalidateNotice  = user32Tray.NewProc("InvalidateRect")
)

// NoticeStyle 只携带通知需要的外观选项，不向消息线程传递完整配置。
type NoticeStyle struct {
	Light    bool
	Backdrop string
}

type noticePalette struct {
	background, border, divider uintptr
	title, body, muted, accent  uintptr
	opacity                     uintptr
	blur                        uint32
}

// 与页面色值保持相同的 RGB 写法，仅在调用 GDI 时交换红蓝通道。
func noticeColor(rgb uintptr) uintptr {
	return (rgb&0xff)<<16 | (rgb & 0xff00) | rgb>>16
}

func (s NoticeStyle) colors() noticePalette {
	c := noticePalette{title: 0xf6f9ff, body: 0xd7e2f1, muted: 0xb0c1d8, accent: 0x8ce6c8, border: 0x3b4d68, divider: 0x2a3a52}
	if s.Light {
		c = noticePalette{title: 0x0f1d33, body: 0x283e5c, muted: 0x455c7a, accent: 0x03634d, border: 0x9fb8d4, divider: 0xc8daec}
	}
	// 分层窗口的透明度也会影响文字，保留足够的清透底色以便在亮暗桌面上清晰阅读。
	switch s.Backdrop {
	case "solid":
		c.background, c.opacity = 0x0f1727, 255
		if s.Light {
			c.background = 0xffffff
		}
	case "glass":
		c.background, c.opacity, c.blur = 0x13223a, 214, 4
		c.border, c.divider = 0x6c8db8, 0x3d5474
		if s.Light {
			c.background, c.border, c.divider = 0xedf6ff, 0x8bb0d6, 0xbcd4eb
		}
	default:
		c.background, c.opacity, c.blur = 0x111c30, 236, 4
		c.border, c.divider = 0x4f688b, 0x344966
		if s.Light {
			c.background, c.border = 0xf4f9ff, 0xa2bdd9
		}
	}
	return c
}

func (p *noticeWindow) alpha() uintptr {
	return p.palette.opacity * uintptr(max(0, 12-p.ticks)) / 12
}

// 在托盘消息线程原地更新，保留会话目标、窗口句柄和淡出进度。
func (p *noticeWindow) applyStyle(style NoticeStyle) error {
	p.style, p.palette = style, style.colors()
	if ok, _, err := procLayerAlpha.Call(p.hwnd, 0, p.alpha(), 2); ok == 0 {
		return err
	}
	// 与主窗口一致使用实时 Acrylic 模糊，系统不支持时仍使用分层透明度。
	if procNoticeComposition.Find() == nil {
		const accentPolicy = 19
		policy := struct{ state, flags, color, animation uint32 }{state: p.palette.blur}
		if policy.state == 4 {
			tintAlpha := uint32(0x44000000)
			if p.style.Backdrop == "glass" {
				tintAlpha = 0x22000000
			}
			policy.flags = accentFlagAllowGradient
			policy.color = tintAlpha | uint32(noticeColor(p.palette.background))
		}
		data := struct {
			attribute uint32
			value     unsafe.Pointer
			size      uintptr
		}{accentPolicy, unsafe.Pointer(&policy), unsafe.Sizeof(policy)}
		procNoticeComposition.Call(p.hwnd, uintptr(unsafe.Pointer(&data)))
	}
	procInvalidateNotice.Call(p.hwnd, 0, 0)
	return nil
}

func parseNotice(payload string) (noticeRequest, error) {
	var data struct {
		Launch string   `xml:"launch,attr"`
		Text   []string `xml:"visual>binding>text"`
	}
	if err := xml.Unmarshal([]byte(payload), &data); err != nil || len(data.Text) != 2 {
		return noticeRequest{}, errors.New("通知格式无效")
	}
	sid, _ := ParseProtocolSessionID(data.Launch)
	return noticeRequest{title: data.Text[0], body: data.Text[1], session: sid}, nil
}

func (t *TrayHost) ShowNotice(ctx context.Context, payload string) error {
	req, err := parseNotice(payload)
	if err != nil {
		return err
	}
	req.ctx, req.reply = ctx, make(chan error, 1)
	t.mu.RLock()
	hwnd, closed := t.hwnd, t.closed
	t.mu.RUnlock()
	if closed || hwnd == 0 {
		return errors.New("托盘已关闭")
	}
	select {
	case t.notices <- req:
	case <-ctx.Done():
		return ctx.Err()
	case <-t.doneCh:
		return context.Canceled
	}
	if ok, _, err := procPostMessageW.Call(uintptr(hwnd), wmNotice, 0, 0); ok == 0 {
		return err
	}
	select {
	case err := <-req.reply:
		return err
	case <-ctx.Done():
		return ctx.Err()
	case <-t.doneCh:
		return context.Canceled
	}
}

func (t *TrayHost) dismissNotice() {
	if p := t.popup; p != nil {
		t.popup = nil
		noticeHosts.Delete(p.hwnd)
		procDestroyWindow.Call(p.hwnd)
		if p.custom {
			procDestroyIcon.Call(uintptr(p.icon))
		}
	}
}

func (p *noticeWindow) px(v int) int { return (v*p.dpi + 48) / 96 }

func (t *TrayHost) showNotice(req noticeRequest) error {
	t.mu.RLock()
	muted := t.closed || t.state.DND || t.state.Private
	appearance := t.state.NoticeStyle
	t.mu.RUnlock()
	if muted || req.ctx.Err() != nil {
		return nil
	}
	inst, _, _ := procGetModuleHandleW.Call(0)
	registerNotice.Do(func() {
		cursor, _, _ := user32Tray.NewProc("LoadCursorW").Call(0, 32649)
		cls := wndClassExW{CbSize: uint32(unsafe.Sizeof(wndClassExW{})), LpfnWndProc: syscall.NewCallback(noticeProc), HInstance: windows.Handle(inst), HCursor: windows.Handle(cursor), LpszClassName: noticeClass}
		if ok, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&cls))); ok == 0 {
			noticeErr = err
		}
	})
	if noticeErr != nil {
		return noticeErr
	}
	r, _ := MainBounds()
	work, dpi, err := GetMonitorWorkAreaForPoint(r.Left+r.Width()/2, r.Top+r.Height()/2)
	if err != nil {
		return err
	}
	p := &noticeWindow{host: t, req: req, dpi: int(dpi)}
	w, h, gap := p.px(362), p.px(126), p.px(16)
	x, y := work.Right-w-gap, work.Bottom-h-gap
	if r.Bottom > y && r.Right > x && r.Left-w-gap >= work.Left {
		x = r.Left - w - gap
	}
	// 置顶工具窗，分层透明度用于背景和淡出，显示时禁止激活。
	const style = 0x08000000 | 0x00080000 | 0x80 | 8
	hwnd, _, err := procCreateWindowExW.Call(style, uintptr(unsafe.Pointer(noticeClass)), 0, 0x80000000, uintptr(x), uintptr(y), uintptr(w), uintptr(h), 0, 0, inst, 0)
	if hwnd == 0 {
		return err
	}
	t.dismissNotice()
	p.hwnd = hwnd
	t.popup = p
	p.icon, p.custom = createTrayIcon(p.px(34))
	noticeHosts.Store(hwnd, p)
	region, _, _ := gdi32DLL.NewProc("CreateRoundRectRgn").Call(0, 0, uintptr(w+1), uintptr(h+1), uintptr(p.px(24)), uintptr(p.px(24)))
	if region != 0 {
		if ok, _, _ := user32Tray.NewProc("SetWindowRgn").Call(hwnd, region, 0); ok == 0 {
			procDeleteObject.Call(region)
		}
	}
	if err := p.applyStyle(appearance); err != nil {
		t.dismissNotice()
		return err
	}
	if ok, _, err := procTimer.Call(hwnd, 1, 6500, 0); ok == 0 {
		t.dismissNotice()
		return err
	}
	user32Tray.NewProc("ShowWindow").Call(hwnd, 4)
	return nil
}

func noticeProc(hwnd uintptr, msg uint32, w, l uintptr) uintptr {
	if raw, ok := noticeHosts.Load(hwnd); ok {
		p := raw.(*noticeWindow)
		switch msg {
		case 0x21:
			return 3 // 鼠标点击也不激活提示窗
		case 0x14:
			return 1
		case 0x0f:
			var paint struct {
				dc              uintptr
				erase           int32
				rect            winRect
				restore, update int32
				reserved        [32]byte
			}
			dc, _, _ := user32Tray.NewProc("BeginPaint").Call(hwnd, uintptr(unsafe.Pointer(&paint)))
			p.draw(dc)
			user32Tray.NewProc("EndPaint").Call(hwnd, uintptr(unsafe.Pointer(&paint)))
			return 0
		case 0x318:
			p.draw(w)
			return 0
		case 0x113:
			p.ticks++
			if p.ticks >= 12 {
				p.host.dismissNotice()
				return 0
			}
			procLayerAlpha.Call(hwnd, 0, p.alpha(), 2)
			if p.ticks == 1 {
				procTimer.Call(hwnd, 1, 18, 0)
			}
			return 0
		case wmClose:
			p.host.dismissNotice()
			return 0
		case wmLButtonUp:
			closeButton := int(l&0xffff) >= p.px(320) && int(l>>16&0xffff) < p.px(42)
			p.host.dismissNotice()
			if !closeButton && p.host.callbacks.OnNotice != nil {
				go p.host.callbacks.OnNotice(p.req.session)
			}
			return 0
		}
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), w, l)
	return ret
}

func (p *noticeWindow) draw(dc uintptr) {
	box := func(x, y, r, b int) winRect {
		return winRect{int32(p.px(x)), int32(p.px(y)), int32(p.px(r)), int32(p.px(b))}
	}
	fill := func(rect winRect, color uintptr) {
		brush, _, _ := procBrush.Call(noticeColor(color))
		procFill.Call(dc, uintptr(unsafe.Pointer(&rect)), brush)
		procDeleteObject.Call(brush)
	}
	c := p.palette
	fill(box(0, 0, 362, 126), c.border)
	fill(box(1, 1, 361, 125), c.background)
	fill(box(58, 105, 342, 106), c.divider)
	fill(box(58, 105, 98, 106), c.accent)
	user32Tray.NewProc("DrawIconEx").Call(dc, uintptr(p.px(14)), uintptr(p.px(15)), uintptr(p.icon), uintptr(p.px(34)), uintptr(p.px(34)), 0, 0, 3)
	gdi32DLL.NewProc("SetBkMode").Call(dc, 1)
	text := func(s string, rect winRect, size, weight int, color, flags uintptr) {
		font, _, _ := procFont.Call(uintptr(-p.px(size)), 0, 0, 0, uintptr(weight), 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("Microsoft YaHei UI"))))
		old, _, _ := procSelect.Call(dc, font)
		procTextColor.Call(dc, noticeColor(color))
		procText.Call(dc, uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(s))), 0xffffffff, uintptr(unsafe.Pointer(&rect)), flags|0x800|0x8000)
		procSelect.Call(dc, old)
		procDeleteObject.Call(font)
	}
	text("Sidexis", box(58, 11, 300, 29), 12, 600, c.accent, 0x20)
	text("×", box(321, 6, 355, 39), 21, 400, c.muted, 0x25)
	text(p.req.title, box(58, 32, 337, 55), 15, 700, c.title, 0x20)
	text(p.req.body, box(58, 59, 342, 101), 13, 400, c.body, 0x10|0x2000)
}
