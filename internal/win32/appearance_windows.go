//go:build windows

package win32

import (
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	// DWM 窗口属性常量
	dwmwaUseImmersiveDarkModeOld = 19
	dwmwaUseImmersiveDarkMode    = 20
	dwmwaWindowCornerPreference  = 33
	dwmwaBorderColor             = 34
	dwmwaSystemBackdropType      = 38

	// DWMWCP_ROUND 启用 Windows 11 原生硬件抗锯齿 8px 圆角与柔和投影
	dwmwcpRound = 2
	// DWMWA_COLOR_NONE 隐藏系统默认灰边，由前端光学高光玻璃描边统一接管外框
	dwmwaColorNone uint32 = 0xFFFFFFFE
	// DWMSBT_NONE 关闭失焦即退化为死灰的系统 Backdrop，改由 WCA 实时模糊承接
	dwmsbtNone            uint32 = 1
	dwmsbtTransientWindow uint32 = 3

	// SetWindowCompositionAttribute 常量
	wcaAccentPolicy               = 19
	accentDisabled                = 0
	accentEnableGradient          = 1
	accentEnableBlurBehind        = 3
	accentEnableAcrylicBlurBehind = 4
	accentFlagAllowGradient       = 2

	personalizeRegistryPath = `SOFTWARE\Microsoft\Windows\CurrentVersion\Themes\Personalize`
)

var (
	dwmapiDLL                   = windows.NewLazySystemDLL("dwmapi.dll")
	procDwmSetWindowAttribute   = dwmapiDLL.NewProc("DwmSetWindowAttribute")
	procWindowCompositionAttrib = user32Monitor.NewProc("SetWindowCompositionAttribute")
)

type accentPolicy struct {
	AccentState   uint32
	AccentFlags   uint32
	GradientColor uint32
	AnimationID   uint32
}

type windowCompositionAttribData struct {
	Attribute uint32
	Data      unsafe.Pointer
	SizeOf    uintptr
}

// WindowMaterial 描述解析后的原生 DWM 与 WCA 窗口材质参数
type WindowMaterial struct {
	UseDarkMode   bool
	DwmBackdrop   uint32
	CornerPref    uint32
	BorderColor   uint32
	AccentState   uint32
	AccentFlags   uint32
	GradientColor uint32
}

// abgrColor 将 RGBA 通道打包为 WCA Acrylic 所需的 0xAABBGGRR 格式
func abgrColor(alpha, r, g, b uint8) uint32 {
	return uint32(alpha)<<24 | uint32(b)<<16 | uint32(g)<<8 | uint32(r)
}

// IsSystemTransparencyEnabled 读取 Windows“透明效果”开关状态（读取失败时默认视为开启）
func IsSystemTransparencyEnabled() bool {
	key, err := registry.OpenKey(registry.CURRENT_USER, personalizeRegistryPath, registry.QUERY_VALUE)
	if err != nil {
		return true
	}
	defer key.Close()

	val, _, err := key.GetIntegerValue("EnableTransparency")
	if err != nil {
		return true
	}
	return val != 0
}

// ResolveWindowMaterial 按主题、背景模式与系统透明开关计算原生窗口玻璃材质策略
func ResolveWindowMaterial(theme, backdropMode string, transparencyEnabled bool) WindowMaterial {
	light := strings.EqualFold(strings.TrimSpace(theme), "light")
	mode := strings.ToLower(strings.TrimSpace(backdropMode))

	mat := WindowMaterial{
		UseDarkMode: !light,
		DwmBackdrop: dwmsbtNone,
		CornerPref:  dwmwcpRound,
		BorderColor: dwmwaColorNone,
	}

	switch mode {
	case "solid":
		mat.AccentState = accentDisabled
		return mat
	case "glass":
		if !transparencyEnabled {
			// 系统关闭透明效果时回退清透纯色基底，避免 WebView 透明区发黑或露底
			mat.AccentState = accentEnableGradient
			mat.AccentFlags = accentFlagAllowGradient
			if light {
				mat.GradientColor = abgrColor(0xFF, 0xEE, 0xF5, 0xFC)
			} else {
				mat.GradientColor = abgrColor(0xFF, 0x0B, 0x13, 0x22)
			}
			return mat
		}
		mat.AccentState = accentEnableAcrylicBlurBehind
		mat.AccentFlags = accentFlagAllowGradient
		if light {
			// 极低浊度冰晶微染，保证背后色彩自然透出且失焦不发灰
			mat.GradientColor = abgrColor(0x0E, 0xF5, 0xFA, 0xFF)
		} else {
			// 极低浊度深蓝晶微染，保持冷邃澄澈
			mat.GradientColor = abgrColor(0x0A, 0x08, 0x11, 0x1F)
		}
		return mat
	default: // acrylic（默认半透明磨砂玻璃）
		if !transparencyEnabled {
			mat.AccentState = accentEnableGradient
			mat.AccentFlags = accentFlagAllowGradient
			if light {
				mat.GradientColor = abgrColor(0xFF, 0xF0, 0xF6, 0xFC)
			} else {
				mat.GradientColor = abgrColor(0xFF, 0x0D, 0x15, 0x24)
			}
			return mat
		}
		mat.AccentState = accentEnableAcrylicBlurBehind
		mat.AccentFlags = accentFlagAllowGradient
		if light {
			mat.GradientColor = abgrColor(0x30, 0xF2, 0xF8, 0xFF)
		} else {
			mat.GradientColor = abgrColor(0x26, 0x0A, 0x13, 0x22)
		}
		return mat
	}
}

// ApplyMainWindowAppearance 同步更新主窗口的原生 DWM 暗亮属性、圆角、外框与失焦不退化的玻璃材质
func ApplyMainWindowAppearance(theme, backdropMode string) bool {
	hwnd := mainHandle()
	if hwnd == 0 {
		return false
	}
	mat := ResolveWindowMaterial(theme, backdropMode, IsSystemTransparencyEnabled())
	return applyWindowMaterial(hwnd, mat)
}

func applyWindowMaterial(hwnd uintptr, mat WindowMaterial) bool {
	if hwnd == 0 {
		return false
	}

	var darkVal uint32
	if mat.UseDarkMode {
		darkVal = 1
	}
	if setDwmUint32(hwnd, dwmwaUseImmersiveDarkMode, darkVal) != 0 {
		_ = setDwmUint32(hwnd, dwmwaUseImmersiveDarkModeOld, darkVal)
	}
	_ = setDwmUint32(hwnd, dwmwaWindowCornerPreference, mat.CornerPref)
	_ = setDwmUint32(hwnd, dwmwaBorderColor, mat.BorderColor)
	_ = setDwmUint32(hwnd, dwmwaSystemBackdropType, mat.DwmBackdrop)

	if procWindowCompositionAttrib.Find() == nil {
		if setAccentPolicy(hwnd, mat.AccentState, mat.AccentFlags, mat.GradientColor) {
			return true
		}
		// 若极端环境不支持 AcrylicBlurBehind，平滑降级至 BlurBehind
		if mat.AccentState == accentEnableAcrylicBlurBehind {
			if setAccentPolicy(hwnd, accentEnableBlurBehind, 0, 0) {
				return true
			}
		}
	}

	// 兜底：若 WCA 不可用且请求半透明/玻璃模式，尝试系统 DWM TransientWindow
	if mat.AccentState == accentEnableAcrylicBlurBehind || mat.AccentState == accentEnableBlurBehind {
		_ = setDwmUint32(hwnd, dwmwaSystemBackdropType, dwmsbtTransientWindow)
	}
	return true
}

func setDwmUint32(hwnd uintptr, attr uint32, val uint32) uintptr {
	if procDwmSetWindowAttribute.Find() != nil {
		return 1
	}
	hr, _, _ := procDwmSetWindowAttribute.Call(
		hwnd,
		uintptr(attr),
		uintptr(unsafe.Pointer(&val)),
		unsafe.Sizeof(val),
	)
	return hr
}

func setAccentPolicy(hwnd uintptr, state, flags, color uint32) bool {
	policy := accentPolicy{
		AccentState:   state,
		AccentFlags:   flags,
		GradientColor: color,
	}
	data := windowCompositionAttribData{
		Attribute: wcaAccentPolicy,
		Data:      unsafe.Pointer(&policy),
		SizeOf:    unsafe.Sizeof(policy),
	}
	ok, _, _ := procWindowCompositionAttrib.Call(hwnd, uintptr(unsafe.Pointer(&data)))
	return ok != 0
}
