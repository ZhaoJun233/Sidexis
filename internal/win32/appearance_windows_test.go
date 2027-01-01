//go:build windows

package win32

import "testing"

func TestResolveWindowMaterial(t *testing.T) {
	t.Run("深浅主题与三种背景模式正确映射", func(t *testing.T) {
		darkGlass := ResolveWindowMaterial("dark", "glass", true)
		lightGlass := ResolveWindowMaterial("light", "glass", true)
		darkAcrylic := ResolveWindowMaterial("dark", "acrylic", true)
		lightAcrylic := ResolveWindowMaterial("light", "acrylic", true)
		darkSolid := ResolveWindowMaterial("dark", "solid", true)

		if !darkGlass.UseDarkMode || lightGlass.UseDarkMode {
			t.Fatalf("暗亮主题标记错误: dark=%v light=%v", darkGlass.UseDarkMode, lightGlass.UseDarkMode)
		}
		for _, m := range []WindowMaterial{darkGlass, lightGlass, darkAcrylic, lightAcrylic, darkSolid} {
			if m.DwmBackdrop != dwmsbtNone {
				t.Fatalf("应关闭失焦退灰的系统 Backdrop: got %d", m.DwmBackdrop)
			}
			if m.CornerPref != dwmwcpRound || m.BorderColor != dwmwaColorNone {
				t.Fatalf("圆角与外框属性异常: %+v", m)
			}
		}

		// glass 与 acrylic 均应启用失焦不退化的实时 Acrylic 模糊，且 glass 浊度低于 acrylic
		if darkGlass.AccentState != accentEnableAcrylicBlurBehind || lightGlass.AccentState != accentEnableAcrylicBlurBehind {
			t.Fatalf("透明玻璃模式应使用实时 Acrylic 模糊: dark=%d light=%d", darkGlass.AccentState, lightGlass.AccentState)
		}
		if darkAcrylic.AccentState != accentEnableAcrylicBlurBehind || lightAcrylic.AccentState != accentEnableAcrylicBlurBehind {
			t.Fatalf("半透明模式应使用实时 Acrylic 模糊: dark=%d light=%d", darkAcrylic.AccentState, lightAcrylic.AccentState)
		}
		if darkGlass.GradientColor>>24 >= darkAcrylic.GradientColor>>24 {
			t.Fatalf("深色透明玻璃 alpha 应低于半透明: glass=%#x acrylic=%#x", darkGlass.GradientColor, darkAcrylic.GradientColor)
		}
		if lightGlass.GradientColor>>24 >= lightAcrylic.GradientColor>>24 {
			t.Fatalf("浅色透明玻璃 alpha 应低于半透明: glass=%#x acrylic=%#x", lightGlass.GradientColor, lightAcrylic.GradientColor)
		}
		if darkSolid.AccentState != accentDisabled {
			t.Fatalf("不透明模式应关闭 WCA 模糊: got %d", darkSolid.AccentState)
		}
	})

	t.Run("系统关闭透明效果时平滑降级为纯净不透明基底", func(t *testing.T) {
		darkFallback := ResolveWindowMaterial("dark", "glass", false)
		lightFallback := ResolveWindowMaterial("light", "acrylic", false)
		if darkFallback.AccentState != accentEnableGradient || darkFallback.GradientColor>>24 != 0xFF {
			t.Fatalf("深色降级基底异常: %+v", darkFallback)
		}
		if lightFallback.AccentState != accentEnableGradient || lightFallback.GradientColor>>24 != 0xFF {
			t.Fatalf("浅色降级基底异常: %+v", lightFallback)
		}
	})

	t.Run("ABGR 通道打包顺序正确", func(t *testing.T) {
		got := abgrColor(0x12, 0xAA, 0xBB, 0xCC)
		want := uint32(0x12CCBBAA)
		if got != want {
			t.Fatalf("ABGR 颜色打包错误: got=%#08x want=%#08x", got, want)
		}
	})
}
