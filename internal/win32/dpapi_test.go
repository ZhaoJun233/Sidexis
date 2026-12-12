//go:build windows

package win32

import (
	"strings"
	"testing"
)

func TestDPAPIProtectAndUnprotectRoundTrip(t *testing.T) {
	secret := "sk-or-v1-sidexis-readonly-token-1234567890"
	protected, err := ProtectString(secret)
	if err != nil {
		t.Fatalf("DPAPI 加密失败: %v", err)
	}
	if !IsProtectedString(protected) {
		t.Fatalf("密文应携带 dpapi: 前缀，实际 %s", protected)
	}
	if strings.Contains(protected, secret) {
		t.Fatal("密文不得包含明文秘钥")
	}

	plain, err := UnprotectString(protected)
	if err != nil {
		t.Fatalf("DPAPI 解密失败: %v", err)
	}
	if plain != secret {
		t.Fatalf("解密结果不匹配: got=%q want=%q", plain, secret)
	}

	if _, err := UnprotectString("not-dpapi-payload"); err == nil {
		t.Fatal("非法密文格式应返回错误")
	}
}

func TestCalcDockRectWideQueryDirectionAndClamp(t *testing.T) {
	work := WorkArea{Left: 0, Top: 0, Right: 1920, Bottom: 1040}

	// 停靠右侧：从 320px 展开到 560px 应向左拓宽且右边缘紧贴 1920
	narrowRight := CalcDockRectWithWidth(work, 96, false, ExpandedWidthDIP, "right", 0)
	wideRight := CalcDockRectWithWidth(work, 96, false, WideQueryWidthDIP, "right", 0)
	if wideRight.LogicalWidth != WideQueryWidthDIP {
		t.Fatalf("期望宽视图宽度 560，实际 %d", wideRight.LogicalWidth)
	}
	if wideRight.RelX >= narrowRight.RelX {
		t.Fatalf("停靠右侧时宽视图应向左展开: narrowX=%d wideX=%d", narrowRight.RelX, wideRight.RelX)
	}
	if wideRight.RelX+wideRight.PhysicalWidth != work.Width() {
		t.Fatalf("停靠右侧宽视图右边缘应紧贴工作区: right=%d workW=%d", wideRight.RelX+wideRight.PhysicalWidth, work.Width())
	}

	// 停靠左侧：展开到 560px 应向右拓宽且左边缘保持 0
	wideLeft := CalcDockRectWithWidth(work, 96, false, WideQueryWidthDIP, "left", 0)
	if wideLeft.RelX != 0 || wideLeft.PhysicalWidth != WideQueryWidthDIP {
		t.Fatalf("停靠左侧宽视图坐标异常: %+v", wideLeft)
	}

	// 极窄工作区边界钳制：不得越界
	tinyWork := WorkArea{Left: 0, Top: 0, Right: 480, Bottom: 800}
	clamped := CalcDockRectWithWidth(tinyWork, 96, false, WideQueryWidthDIP, "right", 0)
	if clamped.PhysicalWidth > tinyWork.Width() || clamped.RelX < 0 {
		t.Fatalf("超窄显示器应钳制宽度不越界: %+v", clamped)
	}
}
