//go:build windows

package win32

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	// Win32 窗口与托盘消息常量
	wmDestroy     = 0x0002
	wmClose       = 0x0010
	wmCommand     = 0x0111
	wmHotkey      = 0x0312
	wmApp         = 0x8000
	wmTrayIcon    = wmApp + 1
	wmRebindKey   = wmApp + 2
	wmShowBalloon = wmApp + 3
	wmUpdateTip   = wmApp + 4
	wmNotice      = wmApp + 5

	wmLButtonUp     = 0x0202
	wmLButtonDblClk = 0x0203
	wmRButtonUp     = 0x0205
	wmContextMenu   = 0x007B

	// Shell_NotifyIconW 标志位
	nimAdd    = 0x00000000
	nimModify = 0x00000001
	nimDelete = 0x00000002

	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004
	nifInfo    = 0x00000010
	niifInfo   = 0x00000001

	// 全局热键修饰位
	modAlt      = 0x0001
	modControl  = 0x0002
	modShift    = 0x0004
	modWin      = 0x0008
	modNoRepeat = 0x4000

	// 托盘右键菜单命令 ID
	menuIDToggleCollapse = 1001
	menuIDToggleTop      = 1002
	menuIDToggleDND      = 1003
	menuIDToggleAuto     = 1004
	menuIDQuit           = 1005

	mfString      = 0x00000000
	mfSeparator   = 0x00000800
	mfUnchecked   = 0x00000000
	mfChecked     = 0x00000008
	tpmRightBtn   = 0x0002
	tpmBottomAlgn = 0x0020

	idiApplication = 32512
	wsOverlapped   = 0x00000000

	trayIconID   = 1
	globalKeyID  = 1
	trayClassKey = "SidexisHiddenTrayWindowClass"
)

var (
	user32Tray  = windows.NewLazySystemDLL("user32.dll")
	shell32Tray = windows.NewLazySystemDLL("shell32.dll")
	kernel32DLL = windows.NewLazySystemDLL("kernel32.dll")
	gdi32DLL    = windows.NewLazySystemDLL("gdi32.dll")

	procGetModuleHandleW       = kernel32DLL.NewProc("GetModuleHandleW")
	procRegisterClassExW       = user32Tray.NewProc("RegisterClassExW")
	procCreateWindowExW        = user32Tray.NewProc("CreateWindowExW")
	procDestroyWindow          = user32Tray.NewProc("DestroyWindow")
	procDefWindowProcW         = user32Tray.NewProc("DefWindowProcW")
	procGetMessageW            = user32Tray.NewProc("GetMessageW")
	procTranslateMessage       = user32Tray.NewProc("TranslateMessage")
	procDispatchMessageW       = user32Tray.NewProc("DispatchMessageW")
	procPostMessageW           = user32Tray.NewProc("PostMessageW")
	procPostQuitMessage        = user32Tray.NewProc("PostQuitMessage")
	procRegisterWindowMessageW = user32Tray.NewProc("RegisterWindowMessageW")
	procRegisterHotKey         = user32Tray.NewProc("RegisterHotKey")
	procUnregisterHotKey       = user32Tray.NewProc("UnregisterHotKey")
	procLoadIconW              = user32Tray.NewProc("LoadIconW")
	procGetSystemMetrics       = user32Tray.NewProc("GetSystemMetrics")
	procDestroyIcon            = user32Tray.NewProc("DestroyIcon")
	procCreateIconIndirect     = user32Tray.NewProc("CreateIconIndirect")
	procCreatePopupMenu        = user32Tray.NewProc("CreatePopupMenu")
	procDestroyMenu            = user32Tray.NewProc("DestroyMenu")
	procAppendMenuW            = user32Tray.NewProc("AppendMenuW")
	procTrackPopupMenu         = user32Tray.NewProc("TrackPopupMenu")
	procSetForegroundWindow    = user32Tray.NewProc("SetForegroundWindow")
	procGetCursorPos           = user32Tray.NewProc("GetCursorPos")
	procShellNotifyIconW       = shell32Tray.NewProc("Shell_NotifyIconW")
	procCreateDIBSection       = gdi32DLL.NewProc("CreateDIBSection")
	procCreateBitmap           = gdi32DLL.NewProc("CreateBitmap")
	procDeleteObject           = gdi32DLL.NewProc("DeleteObject")
)

type wndClassExW struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     windows.Handle
	HIcon         windows.Handle
	HCursor       windows.Handle
	HbrBackground windows.Handle
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       windows.Handle
}

type point struct {
	X int32
	Y int32
}

type winMsg struct {
	Hwnd    windows.Handle
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      point
}

type notifyIconDataW struct {
	CbSize            uint32
	Hwnd              windows.Handle
	UID               uint32
	UFlags            uint32
	UCallbackMessage  uint32
	HIcon             windows.Handle
	SzTip             [128]uint16
	DwState           uint32
	DwStateMask       uint32
	SzInfo            [256]uint16
	UVersionOrTimeout uint32
	SzInfoTitle       [64]uint16
	DwInfoFlags       uint32
	GuidItem          windows.GUID
	HBalloonIcon      windows.Handle
}

type bitmapInfoHeader struct {
	BiSize          uint32
	BiWidth         int32
	BiHeight        int32
	BiPlanes        uint16
	BiBitCount      uint16
	BiCompression   uint32
	BiSizeImage     uint32
	BiXPelsPerMeter int32
	BiYPelsPerMeter int32
	BiClrUsed       uint32
	BiClrImportant  uint32
}

type iconInfo struct {
	FIcon    int32
	XHotspot uint32
	YHotspot uint32
	HbmMask  windows.Handle
	HbmColor windows.Handle
}

// TrayState 保存系统托盘右键菜单勾选状态与悬停提示
type TrayState struct {
	NoticeStyle       NoticeStyle
	Collapsed         bool
	AlwaysOnTop       bool
	Private           bool
	DND               bool
	AutoStartReadOnly bool
	AutoStart         bool
	Tooltip           string
}

// TrayCallbacks 定义托盘菜单与全局热键触发后的异步回调
type TrayCallbacks struct {
	OnToggleCollapsed   func()
	OnToggleAlwaysOnTop func()
	OnToggleDND         func()
	OnToggleAutoStart   func()
	OnShow              func()
	OnNotice            func(string)
	OnQuit              func()
	OnHotkeyTriggered   func()
}

type rebindRequest struct {
	mods  uint32
	vk    uint32
	reply chan error
}

type balloonRequest struct {
	title string
	body  string
}

// TrayHost 在单个锁定 OS 线程的隐藏消息窗口中同时托管系统托盘与全局热键
type TrayHost struct {
	rebindMu         sync.Mutex
	postRebind       func(windows.Handle) error
	mu               sync.RWMutex
	hwnd             windows.Handle
	hIcon            windows.Handle
	customIcon       bool
	state            TrayState
	callbacks        TrayCallbacks
	hotkeyRegistered bool
	hotkeyMods       uint32
	hotkeyVK         uint32
	closed           bool
	pendingRebind    *rebindRequest
	pendingBalloon   *balloonRequest
	notices          chan noticeRequest
	popup            *noticeWindow

	readyCh chan error
	doneCh  chan struct{}
}

var (
	registerClassOnce sync.Once
	registerClassErr  error
	taskbarCreatedMsg uint32

	trayHostsMu sync.RWMutex
	trayHosts   = map[windows.Handle]*TrayHost{}
)

// ParseHotkey 解析形如 "Alt+Shift+S" 的快捷键字符串，返回 Win32 修饰位、虚拟键码与归一化文案
func ParseHotkey(spec string) (mods uint32, vk uint32, normalized string, err error) {
	trimmed := strings.TrimSpace(spec)
	if trimmed == "" {
		return 0, 0, "", errors.New("快捷键不能为空")
	}

	parts := strings.Split(trimmed, "+")
	var hasAlt, hasCtrl, hasShift, hasWin bool
	var keyToken string

	for _, raw := range parts {
		tok := strings.TrimSpace(raw)
		if tok == "" {
			continue
		}
		switch strings.ToLower(tok) {
		case "alt":
			hasAlt = true
		case "ctrl", "control":
			hasCtrl = true
		case "shift":
			hasShift = true
		case "win", "super", "meta":
			hasWin = true
		default:
			if keyToken != "" {
				return 0, 0, "", fmt.Errorf("快捷键包含多个主键: %s", spec)
			}
			keyToken = tok
		}
	}

	if !hasAlt && !hasCtrl && !hasShift && !hasWin {
		return 0, 0, "", fmt.Errorf("全局快捷键必须包含至少一个修饰键（Alt/Ctrl/Shift/Win）: %s", spec)
	}
	if keyToken == "" {
		return 0, 0, "", fmt.Errorf("快捷键缺少主键: %s", spec)
	}

	vk, keyNorm, err := parseVirtualKey(keyToken)
	if err != nil {
		return 0, 0, "", err
	}

	var normParts []string
	if hasCtrl {
		mods |= modControl
		normParts = append(normParts, "Ctrl")
	}
	if hasAlt {
		mods |= modAlt
		normParts = append(normParts, "Alt")
	}
	if hasShift {
		mods |= modShift
		normParts = append(normParts, "Shift")
	}
	if hasWin {
		mods |= modWin
		normParts = append(normParts, "Win")
	}
	mods |= modNoRepeat
	normParts = append(normParts, keyNorm)

	return mods, vk, strings.Join(normParts, "+"), nil
}

func parseVirtualKey(token string) (uint32, string, error) {
	upper := strings.ToUpper(strings.TrimSpace(token))
	if len(upper) == 1 {
		ch := upper[0]
		if ch >= 'A' && ch <= 'Z' {
			return uint32(ch), upper, nil
		}
		if ch >= '0' && ch <= '9' {
			return uint32(ch), upper, nil
		}
	}
	switch upper {
	case "F1", "F2", "F3", "F4", "F5", "F6", "F7", "F8", "F9", "F10", "F11", "F12":
		var n int
		_, _ = fmt.Sscanf(upper, "F%d", &n)
		return uint32(0x70 + n - 1), upper, nil
	case "SPACE":
		return 0x20, "Space", nil
	case "TAB":
		return 0x09, "Tab", nil
	case "ENTER", "RETURN":
		return 0x0D, "Enter", nil
	case "ESC", "ESCAPE":
		return 0x1B, "Esc", nil
	case "`", "BACKQUOTE", "OEM_3":
		return 0xC0, "`", nil
	default:
		return 0, "", fmt.Errorf("不支持的快捷键主键: %s", token)
	}
}

// StartTrayHost 启动单 OS 线程隐藏消息循环，托管系统托盘图标与全局快捷键
func StartTrayHost(ctx context.Context, initialState TrayState, initialHotkey string, cb TrayCallbacks) (*TrayHost, error) {
	if initialState.Tooltip == "" {
		initialState.Tooltip = "Sidexis - AI Agent 观测侧边栏"
	}

	var initMods, initVK uint32
	if strings.TrimSpace(initialHotkey) != "" {
		if m, k, _, err := ParseHotkey(initialHotkey); err == nil {
			initMods = m
			initVK = k
		}
	}

	host := &TrayHost{
		state:      initialState,
		callbacks:  cb,
		hotkeyMods: initMods,
		hotkeyVK:   initVK,
		readyCh:    make(chan error, 1),
		notices:    make(chan noticeRequest, 8),
		doneCh:     make(chan struct{}),
	}

	go host.runMessageLoop(ctx)

	if err := <-host.readyCh; err != nil {
		return nil, err
	}

	// 监听根上下文取消，确保托盘与全局热键按序回收无泄漏
	go func() {
		<-ctx.Done()
		host.Close()
	}()

	return host, nil
}

// UpdateState 更新托盘菜单勾选状态与悬浮提示
func (t *TrayHost) UpdateState(state TrayState) {
	t.mu.Lock()
	if state.Tooltip == "" {
		state.Tooltip = t.state.Tooltip
	}
	if state.Private || state.DND {
		t.pendingBalloon = nil
	}
	t.state = state
	hwnd := t.hwnd
	closed := t.closed
	t.mu.Unlock()

	if !closed && hwnd != 0 {
		var dismiss uintptr
		if state.DND || state.Private {
			dismiss = 1
		}
		procPostMessageW.Call(uintptr(hwnd), wmUpdateTip, dismiss, 0)
	}
}

// RebindHotkey 在消息循环线程上安全解绑旧热键并注册新全局快捷键
func (t *TrayHost) RebindHotkey(spec string) error {
	mods, vk, _, err := ParseHotkey(spec)
	if err != nil {
		return err
	}

	t.rebindMu.Lock()
	defer t.rebindMu.Unlock()
	reply := make(chan error, 1)
	t.mu.Lock()
	if t.closed || t.hwnd == 0 {
		t.mu.Unlock()
		return errors.New("托盘消息循环尚未就绪或已关闭")
	}
	t.pendingRebind = &rebindRequest{mods: mods, vk: vk, reply: reply}
	hwnd := t.hwnd
	t.mu.Unlock()

	if t.postRebind != nil {
		err = t.postRebind(hwnd)
	} else if ok, _, postErr := procPostMessageW.Call(uintptr(hwnd), wmRebindKey, 0, 0); ok == 0 {
		err = fmt.Errorf("发送热键重绑消息失败: %w", postErr)
	}
	if err != nil {
		t.mu.Lock()
		t.pendingRebind = nil
		t.mu.Unlock()
		return err
	}
	select {
	case result := <-reply:
		return result
	case <-t.doneCh:
		return errors.New("托盘消息循环已退出")
	}
}

// ShowBalloon 弹出系统托盘气泡通知（作为 Windows 11 Toast 发送失败时的降级通道）
func (t *TrayHost) ShowBalloon(title, body string) error {
	t.mu.Lock()
	if t.closed || t.hwnd == 0 {
		t.mu.Unlock()
		return errors.New("托盘尚未就绪，无法发送降级气泡")
	}
	if t.state.DND || t.state.Private {
		t.mu.Unlock()
		return nil
	}
	t.pendingBalloon = &balloonRequest{title: title, body: body}
	hwnd := t.hwnd
	t.mu.Unlock()

	procPostMessageW.Call(uintptr(hwnd), wmShowBalloon, 0, 0)
	return nil
}

// Close 通知隐藏消息线程释放托盘图标与全局热键并等待线程退出
func (t *TrayHost) Close() {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		<-t.doneCh
		return
	}
	t.closed = true
	hwnd := t.hwnd
	t.mu.Unlock()

	if hwnd != 0 {
		procPostMessageW.Call(uintptr(hwnd), wmClose, 0, 0)
	}
	<-t.doneCh
}

func (t *TrayHost) runMessageLoop(ctx context.Context) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(t.doneCh)

	if err := ensureTrayWindowClass(); err != nil {
		t.readyCh <- err
		return
	}

	hInstance, _, _ := procGetModuleHandleW.Call(0)
	className, _ := windows.UTF16PtrFromString(trayClassKey)
	winTitle, _ := windows.UTF16PtrFromString("SidexisTrayHost")

	hwndRaw, _, createErr := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(winTitle)),
		wsOverlapped,
		0, 0, 0, 0,
		0, 0,
		hInstance,
		0,
	)
	if hwndRaw == 0 {
		t.readyCh <- fmt.Errorf("创建隐藏托盘消息窗口失败: %w", createErr)
		return
	}
	hwnd := windows.Handle(hwndRaw)

	hIcon, isCustom := createSidexisIcon()
	t.mu.Lock()
	t.hwnd = hwnd
	t.hIcon = hIcon
	t.customIcon = isCustom
	initMods := t.hotkeyMods
	initVK := t.hotkeyVK
	t.mu.Unlock()

	trayHostsMu.Lock()
	trayHosts[hwnd] = t
	trayHostsMu.Unlock()

	defer func() {
		t.dismissNotice()
		t.removeTrayIcon(hwnd)
		if t.hotkeyRegistered {
			procUnregisterHotKey.Call(uintptr(hwnd), globalKeyID)
			t.hotkeyRegistered = false
		}
		trayHostsMu.Lock()
		delete(trayHosts, hwnd)
		trayHostsMu.Unlock()
		if isCustom && hIcon != 0 {
			procDestroyIcon.Call(uintptr(hIcon))
		}
	}()

	// 注册托盘图标
	t.addTrayIcon(hwnd)

	// 注册初始全局热键（若被其他应用占用则记录但不阻断启动）
	if initMods != 0 && initVK != 0 {
		r1, _, _ := procRegisterHotKey.Call(uintptr(hwnd), globalKeyID, uintptr(initMods), uintptr(initVK))
		if r1 != 0 {
			t.hotkeyRegistered = true
		}
	}

	// 启动前若 ctx 已取消则直接退出
	if ctx.Err() != nil {
		procDestroyWindow.Call(uintptr(hwnd))
		t.readyCh <- nil
		return
	}

	t.readyCh <- nil

	var msg winMsg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

func ensureTrayWindowClass() error {
	registerClassOnce.Do(func() {
		hInstance, _, _ := procGetModuleHandleW.Call(0)
		className, _ := windows.UTF16PtrFromString(trayClassKey)
		tbMsgName, _ := windows.UTF16PtrFromString("TaskbarCreated")
		tbMsg, _, _ := procRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(tbMsgName)))
		taskbarCreatedMsg = uint32(tbMsg)

		cls := wndClassExW{
			CbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
			LpfnWndProc:   syscall.NewCallback(trayWndProc),
			HInstance:     windows.Handle(hInstance),
			LpszClassName: className,
		}
		atom, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&cls)))
		if atom == 0 {
			registerClassErr = fmt.Errorf("注册隐藏窗口类失败: %w", err)
		}
	})
	return registerClassErr
}

func trayWndProc(hwnd windows.Handle, msg uint32, wparam, lparam uintptr) uintptr {
	trayHostsMu.RLock()
	host := trayHosts[hwnd]
	trayHostsMu.RUnlock()

	if host != nil {
		if taskbarCreatedMsg != 0 && msg == taskbarCreatedMsg {
			host.addTrayIcon(hwnd)
			return 0
		}

		switch msg {
		case wmNotice:
			select {
			case req := <-host.notices:
				req.reply <- host.showNotice(req)
			default:
			}
			return 0
		case wmHotkey:
			if wparam == globalKeyID && host.callbacks.OnHotkeyTriggered != nil {
				go host.callbacks.OnHotkeyTriggered()
			}
			return 0

		case wmTrayIcon:
			event := uint32(lparam & 0xFFFF)
			switch event {
			case wmLButtonUp, wmLButtonDblClk:
				if host.callbacks.OnShow != nil {
					go host.callbacks.OnShow()
				}
			case wmRButtonUp, wmContextMenu:
				host.showContextMenu(hwnd)
			}
			return 0

		case wmCommand:
			cmdID := uint32(wparam & 0xFFFF)
			host.handleMenuCommand(cmdID)
			return 0

		case wmRebindKey:
			host.handleRebindOnLoopThread(hwnd)
			return 0

		case wmShowBalloon:
			host.handleBalloonOnLoopThread(hwnd)
			return 0

		case wmUpdateTip:
			host.mu.RLock()
			state := host.state
			host.mu.RUnlock()
			if state.DND || state.Private || wparam != 0 {
				host.dismissNotice()
			} else if p := host.popup; p != nil && p.style != state.NoticeStyle {
				if err := p.applyStyle(state.NoticeStyle); err != nil {
					host.dismissNotice()
				}
			}
			host.updateTrayTooltip(hwnd)
			return 0

		case wmClose:
			procDestroyWindow.Call(uintptr(hwnd))
			return 0

		case wmDestroy:
			procPostQuitMessage.Call(0)
			return 0
		}
	}

	ret, _, _ := procDefWindowProcW.Call(uintptr(hwnd), uintptr(msg), wparam, lparam)
	return ret
}

func (t *TrayHost) addTrayIcon(hwnd windows.Handle) {
	t.mu.RLock()
	tip := t.state.Tooltip
	hIcon := t.hIcon
	t.mu.RUnlock()

	var nid notifyIconDataW
	nid.CbSize = uint32(unsafe.Sizeof(nid))
	nid.Hwnd = hwnd
	nid.UID = trayIconID
	nid.UFlags = nifMessage | nifIcon | nifTip
	nid.UCallbackMessage = wmTrayIcon
	nid.HIcon = hIcon
	copyUTF16(nid.SzTip[:], tip)

	procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid)))
}

func (t *TrayHost) updateTrayTooltip(hwnd windows.Handle) {
	t.mu.RLock()
	tip := t.state.Tooltip
	t.mu.RUnlock()

	var nid notifyIconDataW
	nid.CbSize = uint32(unsafe.Sizeof(nid))
	nid.Hwnd = hwnd
	nid.UID = trayIconID
	nid.UFlags = nifTip
	copyUTF16(nid.SzTip[:], tip)

	procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
}

func (t *TrayHost) removeTrayIcon(hwnd windows.Handle) {
	var nid notifyIconDataW
	nid.CbSize = uint32(unsafe.Sizeof(nid))
	nid.Hwnd = hwnd
	nid.UID = trayIconID
	procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
}

func (t *TrayHost) handleRebindOnLoopThread(hwnd windows.Handle) {
	t.mu.Lock()
	req := t.pendingRebind
	t.pendingRebind = nil
	t.mu.Unlock()
	if req == nil {
		return
	}

	if t.hotkeyRegistered {
		procUnregisterHotKey.Call(uintptr(hwnd), globalKeyID)
		t.hotkeyRegistered = false
	}

	r1, _, callErr := procRegisterHotKey.Call(uintptr(hwnd), globalKeyID, uintptr(req.mods), uintptr(req.vk))
	if r1 == 0 {
		// 注册失败时尝试恢复旧热键
		if t.hotkeyMods != 0 && t.hotkeyVK != 0 {
			if ok, _, _ := procRegisterHotKey.Call(uintptr(hwnd), globalKeyID, uintptr(t.hotkeyMods), uintptr(t.hotkeyVK)); ok != 0 {
				t.hotkeyRegistered = true
			}
		}
		req.reply <- fmt.Errorf("注册全局快捷键失败（可能已被其他程序占用）: %w", callErr)
		return
	}

	t.hotkeyMods = req.mods
	t.hotkeyVK = req.vk
	t.hotkeyRegistered = true
	req.reply <- nil
}

func (t *TrayHost) handleBalloonOnLoopThread(hwnd windows.Handle) {
	t.mu.Lock()
	req := t.pendingBalloon
	t.pendingBalloon = nil
	t.mu.Unlock()
	if req == nil {
		return
	}

	var nid notifyIconDataW
	nid.CbSize = uint32(unsafe.Sizeof(nid))
	nid.Hwnd = hwnd
	nid.UID = trayIconID
	nid.UFlags = nifInfo
	nid.DwInfoFlags = niifInfo
	copyUTF16(nid.SzInfoTitle[:], req.title)
	copyUTF16(nid.SzInfo[:], req.body)

	procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
}

func (t *TrayHost) showContextMenu(hwnd windows.Handle) {
	hMenuRaw, _, _ := procCreatePopupMenu.Call()
	if hMenuRaw == 0 {
		return
	}
	defer procDestroyMenu.Call(hMenuRaw)

	t.mu.RLock()
	st := t.state
	t.mu.RUnlock()

	toggleLabel := "折叠为胶囊"
	if st.Collapsed {
		toggleLabel = "展开侧边栏"
	}

	appendMenuItem(hMenuRaw, mfString, menuIDToggleCollapse, toggleLabel)
	appendMenuItem(hMenuRaw, checkedFlag(st.AlwaysOnTop), menuIDToggleTop, "窗口置顶")
	appendMenuItem(hMenuRaw, checkedFlag(st.DND), menuIDToggleDND, "勿扰静音")
	autoFlags := checkedFlag(st.AutoStart)
	if st.AutoStartReadOnly {
		autoFlags |= 1
	} // MF_GRAYED：登记冲突或无法读取。
	appendMenuItem(hMenuRaw, autoFlags, menuIDToggleAuto, "开机自启动")
	procAppendMenuW.Call(hMenuRaw, mfSeparator, 0, 0)
	appendMenuItem(hMenuRaw, mfString, menuIDQuit, "退出 Sidexis")

	var pt point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	procSetForegroundWindow.Call(uintptr(hwnd))
	procTrackPopupMenu.Call(
		hMenuRaw,
		tpmRightBtn|tpmBottomAlgn,
		uintptr(pt.X),
		uintptr(pt.Y),
		0,
		uintptr(hwnd),
		0,
	)
}

func (t *TrayHost) handleMenuCommand(cmdID uint32) {
	switch cmdID {
	case menuIDToggleCollapse:
		if t.callbacks.OnToggleCollapsed != nil {
			go t.callbacks.OnToggleCollapsed()
		}
	case menuIDToggleTop:
		if t.callbacks.OnToggleAlwaysOnTop != nil {
			go t.callbacks.OnToggleAlwaysOnTop()
		}
	case menuIDToggleDND:
		if t.callbacks.OnToggleDND != nil {
			go t.callbacks.OnToggleDND()
		}
	case menuIDToggleAuto:
		if t.callbacks.OnToggleAutoStart != nil {
			go t.callbacks.OnToggleAutoStart()
		}
	case menuIDQuit:
		if t.callbacks.OnQuit != nil {
			go t.callbacks.OnQuit()
		}
	}
}

func appendMenuItem(hMenu uintptr, flags uint32, id uint32, text string) {
	labelPtr, _ := windows.UTF16PtrFromString(text)
	procAppendMenuW.Call(hMenu, uintptr(flags), uintptr(id), uintptr(unsafe.Pointer(labelPtr)))
}

func checkedFlag(checked bool) uint32 {
	if checked {
		return mfString | mfChecked
	}
	return mfString | mfUnchecked
}

func copyUTF16(dst []uint16, s string) {
	if len(dst) == 0 {
		return
	}
	encoded, err := windows.UTF16FromString(s)
	if err != nil {
		dst[0] = 0
		return
	}
	maxLen := len(dst) - 1
	if len(encoded)-1 > maxLen {
		copy(dst[:maxLen], encoded[:maxLen])
		dst[maxLen] = 0
		return
	}
	copy(dst, encoded)
}

func createSidexisIcon() (windows.Handle, bool) {
	const smCXSmallIcon = 49
	width, _, _ := procGetSystemMetrics.Call(smCXSmallIcon)
	return createTrayIcon(min(64, max(16, int(width))))
}

func createTrayIcon(size int) (windows.Handle, bool) {
	bi := bitmapInfoHeader{
		BiSize:        uint32(unsafe.Sizeof(bitmapInfoHeader{})),
		BiWidth:       int32(size),
		BiHeight:      -int32(size), // 自顶向下 DIB
		BiPlanes:      1,
		BiBitCount:    32,
		BiCompression: 0, // BI_RGB
	}
	var bitsPtr unsafe.Pointer
	hColor, _, _ := procCreateDIBSection.Call(
		0,
		uintptr(unsafe.Pointer(&bi)),
		0,
		uintptr(unsafe.Pointer(&bitsPtr)),
		0,
		0,
	)
	if hColor != 0 {
		defer procDeleteObject.Call(hColor)
	}
	if hColor == 0 || bitsPtr == nil {
		fallback, _, _ := procLoadIconW.Call(0, idiApplication)
		return windows.Handle(fallback), false
	}
	imageData := SidexisIcon(size).Pix
	pixels := unsafe.Slice((*byte)(bitsPtr), size*size*4)
	for offset := 0; offset < len(pixels); offset += 4 {
		pixels[offset] = imageData[offset+2]
		pixels[offset+1] = imageData[offset+1]
		pixels[offset+2] = imageData[offset]
		pixels[offset+3] = imageData[offset+3]
	}

	hMask, _, _ := procCreateBitmap.Call(uintptr(size), uintptr(size), 1, 1, 0)
	if hMask == 0 {
		fallback, _, _ := procLoadIconW.Call(0, idiApplication)
		return windows.Handle(fallback), false
	}
	defer procDeleteObject.Call(hMask)

	ii := iconInfo{
		FIcon:    1,
		HbmMask:  windows.Handle(hMask),
		HbmColor: windows.Handle(hColor),
	}
	hIcon, _, _ := procCreateIconIndirect.Call(uintptr(unsafe.Pointer(&ii)))
	if hIcon == 0 {
		fallback, _, _ := procLoadIconW.Call(0, idiApplication)
		return windows.Handle(fallback), false
	}
	return windows.Handle(hIcon), true
}
