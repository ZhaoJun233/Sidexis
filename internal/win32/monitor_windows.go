//go:build windows

package win32

import (
	"context"
	"math"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	// ExpandedWidthDIP 展开态侧边栏默认逻辑宽度（320px）
	ExpandedWidthDIP = 320
	// WideQueryWidthDIP 宽查询视图逻辑宽度（560px，向屏幕内侧展开）
	WideQueryWidthDIP = 560
	// CollapsedWidthDIP 极简胶囊折叠态逻辑宽度（40px）
	CollapsedWidthDIP = 40
	// CollapsedHeightDIP 极简胶囊折叠态逻辑高度（150px）
	CollapsedHeightDIP = 150
	// DefaultVerticalMarginDIP 展开态上下呼吸边距（逻辑像素）
	DefaultVerticalMarginDIP = 16
	// DefaultEdgeGapDIP 胶囊或侧边栏距屏幕边缘的微距（0 表示紧贴边缘）
	DefaultEdgeGapDIP = 0

	monitorDefaultToNearest = 2
	monitorDefaultToPrimary = 1
	mdtEffectiveDPI         = 0
	defaultDPI              = 96
)

var (
	user32Monitor       = windows.NewLazySystemDLL("user32.dll")
	shcoreDLL           = windows.NewLazySystemDLL("shcore.dll")
	procMonitorFromPt   = user32Monitor.NewProc("MonitorFromPoint")
	procGetMonitorInfoW = user32Monitor.NewProc("GetMonitorInfoW")
	procGetDpiForMon    = shcoreDLL.NewProc("GetDpiForMonitor")
	procFindWindow      = user32Monitor.NewProc("FindWindowExW")
	procGetWindowRect   = user32Monitor.NewProc("GetWindowRect")
	procWindowOwner     = user32Monitor.NewProc("GetWindowThreadProcessId")
	procGetWindowDPI    = user32Monitor.NewProc("GetDpiForWindow")
	procSetWindowPos    = user32Monitor.NewProc("SetWindowPos")
)

func mainHandle() uintptr {
	className, _ := windows.UTF16PtrFromString("wailsWindow")
	title, _ := windows.UTF16PtrFromString("Sidexis")
	var handle uintptr
	for {
		handle, _, _ = procFindWindow.Call(0, handle, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(title)))
		if handle == 0 {
			return 0
		}
		var owner uint32
		procWindowOwner.Call(handle, uintptr(unsafe.Pointer(&owner)))
		if owner == windows.GetCurrentProcessId() {
			return handle
		}
	}
}

// MainMoving 只查询本进程主窗口所属线程，不读取前台应用状态。
func MainMoving() (bool, error) {
	h := mainHandle()
	if h == 0 {
		return false, windows.ERROR_INVALID_WINDOW_HANDLE
	}
	tid, _, err := procWindowOwner.Call(h, 0)
	if tid == 0 {
		return false, err
	}
	var info windows.GUIThreadInfo
	info.Size = uint32(unsafe.Sizeof(info))
	if err := windows.GetGUIThreadInfo(uint32(tid), &info); err != nil {
		return false, err
	}
	const guiInMoveSize = 0x0002
	return info.Flags&guiInMoveSize != 0, nil
}

func MainBounds() (WorkArea, bool) {
	var r winRect
	ok, _, _ := procGetWindowRect.Call(mainHandle(), uintptr(unsafe.Pointer(&r)))
	return WorkArea{int(r.Left), int(r.Top), int(r.Right), int(r.Bottom)}, ok != 0
}

// 使用屏幕物理坐标一次性完成尺寸和位置变更，保留焦点及层级。
func PlaceMain(r DockRect) bool {
	const flags = 0x0004 | 0x0010 | 0x0400
	ok, _, _ := procSetWindowPos.Call(mainHandle(), 0, uintptr(r.ScreenX), uintptr(r.ScreenY), uintptr(r.PhysicalWidth), uintptr(r.PhysicalHeight), flags)
	return ok != 0
}

func ResizeCollapsedPill() bool {
	handle := mainHandle()
	dpi, _, _ := procGetWindowDPI.Call(handle)
	if dpi == 0 {
		return false
	}
	const (
		swpNoMove         = 0x0002
		swpNoZOrder       = 0x0004
		swpNoActivate     = 0x0010
		swpNoSendChanging = 0x0400
	)
	width := (CollapsedWidthDIP*dpi + defaultDPI/2) / defaultDPI
	height := (CollapsedHeightDIP*dpi + defaultDPI/2) / defaultDPI
	ok, _, _ := procSetWindowPos.Call(handle, 0, 0, 0, width, height, swpNoMove|swpNoZOrder|swpNoActivate|swpNoSendChanging)
	return ok != 0
}

type winRect struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

type monitorInfo struct {
	CbSize    uint32
	RcMonitor winRect
	RcWork    winRect
	DwFlags   uint32
}

// WorkArea 表示单个显示器的可用工作区（已自动避让 Windows 任务栏），单位为物理像素
type WorkArea struct {
	Left   int
	Top    int
	Right  int
	Bottom int
}

// Width 返回工作区物理宽度
func (w WorkArea) Width() int {
	if w.Right <= w.Left {
		return 0
	}
	return w.Right - w.Left
}

// Height 返回工作区物理高度
func (w WorkArea) Height() int {
	if w.Bottom <= w.Top {
		return 0
	}
	return w.Bottom - w.Top
}

// DockRect 描述贴边计算结果，同时给出 Wails 所需的逻辑宽高与工作区相对物理坐标
type DockRect struct {
	LogicalWidth   int
	LogicalHeight  int
	PhysicalWidth  int
	PhysicalHeight int
	ScreenX        int
	ScreenY        int
	RelX           int
	RelY           int
	ClampedOffset  int
}

// GetMonitorWorkAreaForPoint 查询包含指定物理坐标点的显示器工作区与有效 DPI
func GetMonitorWorkAreaForPoint(x, y int) (WorkArea, uint32, error) {
	// MonitorFromPoint 在 64 位 Windows 上按值传入 POINT（低 32 位 X，高 32 位 Y）
	pt := uintptr(uint32(int32(x))) | (uintptr(uint32(int32(y))) << 32)
	hMon, _, _ := procMonitorFromPt.Call(pt, uintptr(monitorDefaultToNearest))
	if hMon == 0 {
		return GetPrimaryWorkArea()
	}
	return queryMonitorWorkArea(hMon)
}

// GetPrimaryWorkArea 查询主显示器的可用工作区与有效 DPI
func GetPrimaryWorkArea() (WorkArea, uint32, error) {
	hMon, _, _ := procMonitorFromPt.Call(0, uintptr(monitorDefaultToPrimary))
	if hMon == 0 {
		// 极端兜底：按 1920x1040（扣除 40px 任务栏）返回安全默认值
		return WorkArea{Left: 0, Top: 0, Right: 1920, Bottom: 1040}, defaultDPI, nil
	}
	return queryMonitorWorkArea(hMon)
}

func queryMonitorWorkArea(hMon uintptr) (WorkArea, uint32, error) {
	info := monitorInfo{
		CbSize: uint32(unsafe.Sizeof(monitorInfo{})),
	}
	r1, _, callErr := procGetMonitorInfoW.Call(hMon, uintptr(unsafe.Pointer(&info)))
	if r1 == 0 {
		if callErr != nil && callErr != syscall.Errno(0) {
			return WorkArea{}, defaultDPI, callErr
		}
		return WorkArea{Left: 0, Top: 0, Right: 1920, Bottom: 1040}, defaultDPI, nil
	}

	dpi := uint32(defaultDPI)
	if procGetDpiForMon.Find() == nil {
		var dpiX, dpiY uint32
		hr, _, _ := procGetDpiForMon.Call(
			hMon,
			uintptr(mdtEffectiveDPI),
			uintptr(unsafe.Pointer(&dpiX)),
			uintptr(unsafe.Pointer(&dpiY)),
		)
		if hr == 0 && dpiX >= 72 && dpiX <= 480 {
			dpi = dpiX
		}
	}

	return WorkArea{
		Left:   int(info.RcWork.Left),
		Top:    int(info.RcWork.Top),
		Right:  int(info.RcWork.Right),
		Bottom: int(info.RcWork.Bottom),
	}, dpi, nil
}

// CalcDockRect 根据显示器工作区、DPI、展开/胶囊状态与贴边方向计算不越界的窗口矩形
func CalcDockRect(work WorkArea, dpi uint32, collapsed bool, edge string, verticalOffset int) DockRect {
	return CalcDockRectWithWidth(work, dpi, collapsed, ExpandedWidthDIP, edge, verticalOffset)
}

// CalcDockRectWithWidth 支持自定义展开宽度（如 320px 紧凑态或 560px 宽查询态），保持停靠边缘紧贴屏幕
func CalcDockRectWithWidth(work WorkArea, dpi uint32, collapsed bool, expandedWidthDIP int, edge string, verticalOffset int) DockRect {
	if dpi == 0 {
		dpi = defaultDPI
	}
	scale := float64(dpi) / float64(defaultDPI)
	if scale <= 0 {
		scale = 1.0
	}

	workW := work.Width()
	workH := work.Height()
	if workW <= 0 {
		workW = 1920
		work.Right = work.Left + workW
	}
	if workH <= 0 {
		workH = 1040
		work.Bottom = work.Top + workH
	}

	var logicalW, logicalH int
	if collapsed {
		logicalW = CollapsedWidthDIP
		logicalH = CollapsedHeightDIP
	} else {
		if expandedWidthDIP < ExpandedWidthDIP {
			expandedWidthDIP = ExpandedWidthDIP
		}
		logicalW = expandedWidthDIP
		workLogicalH := int(math.Floor(float64(workH) / scale))
		logicalH = workLogicalH - DefaultVerticalMarginDIP*2
		if logicalH < 420 {
			logicalH = maxInt(CollapsedHeightDIP, workLogicalH)
		}
	}

	physW := int(math.Round(float64(logicalW) * scale))
	physH := int(math.Round(float64(logicalH) * scale))
	if physW > workW {
		physW = workW
	}
	if physH > workH {
		physH = workH
	}

	gap := int(math.Round(float64(DefaultEdgeGapDIP) * scale))
	normalizedEdge := strings.ToLower(strings.TrimSpace(edge))

	var relX int
	if normalizedEdge == "left" {
		relX = gap
	} else {
		relX = workW - physW - gap
		if relX < 0 {
			relX = 0
		}
	}

	// 计算默认垂直基准位并钳制偏移量，确保窗口永不漂移出屏幕工作区
	var baseRelY int
	if collapsed {
		// 胶囊默认停靠在工作区右侧中上部（约 35% 处）
		baseRelY = (workH - physH) / 3
	} else {
		baseRelY = (workH - physH) / 2
	}

	relY := baseRelY + int(math.Round(float64(verticalOffset)*scale))
	maxRelY := workH - physH
	if maxRelY < 0 {
		maxRelY = 0
	}
	if relY < 0 {
		relY = 0
	}
	if relY > maxRelY {
		relY = maxRelY
	}
	clampedOffset := int(math.Round(float64(relY-baseRelY) / scale))

	return DockRect{
		LogicalWidth:   logicalW,
		LogicalHeight:  logicalH,
		PhysicalWidth:  physW,
		PhysicalHeight: physH,
		ScreenX:        work.Left + relX,
		ScreenY:        work.Top + relY,
		RelX:           relX,
		RelY:           relY,
		ClampedOffset:  clampedOffset,
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func (w WorkArea) Relative(r WorkArea) (float64, float64) {
	x := max(0, min(r.Left-w.Left, w.Width()-r.Width()))
	y := max(0, min(r.Top-w.Top, w.Height()-r.Height()))
	return float64(x) / float64(max(1, w.Width()-r.Width())), float64(y) / float64(max(1, w.Height()-r.Height()))
}

func (d *DockRect) Restore(w WorkArea, x, y float64) {
	d.RelX = int(math.Round(x * float64(max(0, w.Width()-d.PhysicalWidth))))
	d.RelY = int(math.Round(y * float64(max(0, w.Height()-d.PhysicalHeight))))
	d.ScreenX, d.ScreenY = w.Left+d.RelX, w.Top+d.RelY
}

var procMouseState = user32Monitor.NewProc("GetAsyncKeyState")

func DragButtonDown() bool {
	state, _, _ := procMouseState.Call(1)
	return state&0x8000 != 0
}

func DragPill(ctx context.Context, active func() bool) {
	r, ok := MainBounds()
	var origin point
	read, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&origin)))
	if !ok || read == 0 || !DragButtonDown() {
		return
	}
	ticker := time.NewTicker(8 * time.Millisecond)
	defer ticker.Stop()
	last := origin
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if !active() {
				return
			}
			var pt point
			if read, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt))); read == 0 {
				return
			}
			if pt != last {
				_, dpi, err := GetMonitorWorkAreaForPoint(int(pt.X), int(pt.Y))
				if err != nil {
					return
				}
				width, height := (CollapsedWidthDIP*int(dpi)+48)/96, (CollapsedHeightDIP*int(dpi)+48)/96
				x := int(pt.X) - (int(origin.X)-r.Left)*width/max(1, r.Width())
				y := int(pt.Y) - (int(origin.Y)-r.Top)*height/max(1, r.Height())
				if !PlaceMain(DockRect{ScreenX: x, ScreenY: y, PhysicalWidth: width, PhysicalHeight: height}) {
					return
				}
				last = pt
			}
			if !DragButtonDown() {
				return
			}
		}
	}
}

func VerticalOffsetForPosition(work WorkArea, dpi uint32, collapsed bool, screenY int) int {
	if dpi == 0 {
		dpi = defaultDPI
	}
	base := CalcDockRect(work, dpi, collapsed, "right", 0)
	offset := int(math.Round(float64(screenY-base.ScreenY) * defaultDPI / float64(dpi)))
	return CalcDockRect(work, dpi, collapsed, "right", offset).ClampedOffset
}
