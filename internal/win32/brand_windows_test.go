package win32

import (
	"runtime"
	"testing"

	"golang.org/x/sys/windows"
)

func TestTrayIconSizesAndHandles(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	resources := user32Tray.NewProc("GetGuiResources")
	count := func(kind uintptr) uintptr {
		value, _, _ := resources.Call(uintptr(windows.CurrentProcess()), kind)
		return value
	}
	initial, custom := createSidexisIcon()
	if !custom {
		t.Fatal("无法创建系统当前尺寸的托盘图标")
	}
	if ok, _, err := procDestroyIcon.Call(uintptr(initial)); ok == 0 {
		t.Fatalf("初始图标释放失败: %v", err)
	}
	for _, size := range []int{16, 20, 24, 32} {
		bitmap := SidexisIcon(size)
		if bitmap.Bounds().Dx() != size || bitmap.Bounds().Dy() != size || bitmap.RGBAAt(0, 0).A != 0 {
			t.Fatalf("%dpx 图标尺寸或透明圆角异常", size)
		}
		partial := false
		for offset := 3; offset < len(bitmap.Pix); offset += 4 {
			alpha := bitmap.Pix[offset]
			partial = partial || (alpha > 0 && alpha < 255)
		}
		if !partial || bitmap.RGBAAt(size*7/16, size/2).G < 200 {
			t.Fatalf("%dpx 图标缺少抗锯齿或观测核心", size)
		}
		gdi, user := count(0), count(1)
		for range 10 {
			handle, owned := createTrayIcon(size)
			if !owned || handle == 0 {
				t.Fatalf("%dpx 托盘图标创建失败", size)
			}
			if ok, _, err := procDestroyIcon.Call(uintptr(handle)); ok == 0 {
				t.Fatalf("托盘图标释放失败: %v", err)
			}
		}
		t.Logf("%dpx GDI %d → %d，USER %d → %d", size, gdi, count(0), user, count(1))
		if count(0) > gdi || count(1) > user {
			t.Fatalf("%dpx 托盘图标句柄未回收，GDI %d → %d，USER %d → %d", size, gdi, count(0), user, count(1))
		}
	}
}
