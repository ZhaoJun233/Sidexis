//go:build windows

package win32

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCalcDockRectAndBoundsClamping(t *testing.T) {
	// 模拟 1920x1080 显示器（底部 40px 任务栏，可用工作区 1920x1040），100% DPI
	work := WorkArea{Left: 0, Top: 0, Right: 1920, Bottom: 1040}

	t.Run("展开态右侧贴边并避让任务栏", func(t *testing.T) {
		r := CalcDockRect(work, 96, false, "right", 0)
		if r.LogicalWidth != ExpandedWidthDIP {
			t.Fatalf("展开态逻辑宽度异常: got %d", r.LogicalWidth)
		}
		if r.LogicalHeight != 1040-DefaultVerticalMarginDIP*2 {
			t.Fatalf("展开态逻辑高度异常: got %d", r.LogicalHeight)
		}
		if r.ScreenX+r.PhysicalWidth != work.Right {
			t.Fatalf("右侧未紧贴工作区右边缘: right=%d workRight=%d", r.ScreenX+r.PhysicalWidth, work.Right)
		}
		if r.ScreenY+r.PhysicalHeight > work.Bottom {
			t.Fatalf("底部越过任务栏: bottom=%d workBottom=%d", r.ScreenY+r.PhysicalHeight, work.Bottom)
		}
	})

	t.Run("胶囊态左侧贴边与高DPI缩放", func(t *testing.T) {
		// 150% DPI（144）：40x150 DIP 对应物理尺寸 60x225
		r := CalcDockRect(work, 144, true, "left", 0)
		if r.LogicalWidth != CollapsedWidthDIP || r.LogicalHeight != CollapsedHeightDIP {
			t.Fatalf("胶囊逻辑尺寸错误: %dx%d", r.LogicalWidth, r.LogicalHeight)
		}
		if r.PhysicalWidth != 60 || r.PhysicalHeight != 225 {
			t.Fatalf("150%% DPI 物理尺寸换算错误: %dx%d", r.PhysicalWidth, r.PhysicalHeight)
		}
		if r.RelX != 0 || r.ScreenX != work.Left {
			t.Fatalf("左侧贴边坐标错误: relX=%d screenX=%d", r.RelX, r.ScreenX)
		}
	})

	t.Run("副屏负坐标与超大垂直偏移钳制不越界", func(t *testing.T) {
		secondary := WorkArea{Left: -1920, Top: 0, Right: 0, Bottom: 1040}
		rTop := CalcDockRect(secondary, 96, true, "right", -9999)
		if rTop.ScreenY != secondary.Top {
			t.Fatalf("负偏移未钳制到顶部: got %d", rTop.ScreenY)
		}
		if rTop.ScreenX != -CollapsedWidthDIP {
			t.Fatalf("副屏右边缘坐标错误: got %d", rTop.ScreenX)
		}

		rBot := CalcDockRect(secondary, 96, true, "right", 9999)
		if rBot.ScreenY+rBot.PhysicalHeight != secondary.Bottom {
			t.Fatalf("正偏移未钳制到底部: bottom=%d workBottom=%d", rBot.ScreenY+rBot.PhysicalHeight, secondary.Bottom)
		}
	})
}

func TestGetPrimaryWorkAreaLive(t *testing.T) {
	work, dpi, err := GetPrimaryWorkArea()
	if err != nil {
		t.Fatalf("查询主显示器工作区失败: %v", err)
	}
	if work.Width() <= 0 || work.Height() <= 0 {
		t.Fatalf("主显示器工作区尺寸异常: %+v", work)
	}
	if dpi < 72 {
		t.Fatalf("DPI 异常: %d", dpi)
	}
}

func TestParseHotkey(t *testing.T) {
	mods, vk, norm, err := ParseHotkey("alt + shift + s")
	if err != nil {
		t.Fatalf("解析默认热键失败: %v", err)
	}
	if mods != (modAlt | modShift | modNoRepeat) {
		t.Fatalf("修饰键位异常: %#x", mods)
	}
	if vk != uint32('S') {
		t.Fatalf("虚拟键码异常: %#x", vk)
	}
	if norm != "Alt+Shift+S" {
		t.Fatalf("归一化热键文案异常: %s", norm)
	}

	if _, _, normF, err := ParseHotkey("Ctrl+F9"); err != nil || normF != "Ctrl+F9" {
		t.Fatalf("解析功能键热键失败: norm=%s err=%v", normF, err)
	}

	if _, _, _, err := ParseHotkey("S"); err == nil {
		t.Fatalf("无修饰键的全局热键应报错")
	}
	if _, _, _, err := ParseHotkey("Alt+Shift+InvalidKey"); err == nil {
		t.Fatalf("非法主键应报错")
	}
}

func TestProtocolURIRoundTrip(t *testing.T) {
	uri := BuildSessionProtocolURI("sess-abc_123")
	if uri != "sidexis://session/sess-abc_123" {
		t.Fatalf("构造协议链接错误: %s", uri)
	}

	sid, ok := ParseProtocolSessionID(`"sidexis://session/sess-abc_123/"`)
	if !ok || sid != "sess-abc_123" {
		t.Fatalf("解析协议链接失败: ok=%v sid=%q", ok, sid)
	}

	args := []string{"sidexis.exe", "--mock", "sidexis://session/target-99"}
	if got, found := ExtractProtocolSessionIDFromArgs(args); !found || got != "target-99" {
		t.Fatalf("从命令行参数提取会话失败: found=%v got=%q", found, got)
	}

	for _, id := range []string{"group/child", "tag%20value", "a%2Fb", "项目 & <组>", "/", "a+b?#"} {
		uri := BuildSessionProtocolURI(id)
		if got, ok := ExtractProtocolSessionIDFromArgs([]string{"--mock", uri + "/"}); !ok || got != id {
			t.Errorf("协议往返：%q → %q → %q", id, uri, got)
		}
	}
	for _, raw := range []string{"sidexis://session/", "sidexis://session/%gg", "https://example.com/session/1"} {
		if _, ok := ParseProtocolSessionID(raw); ok {
			t.Errorf("错误接受协议：%s", raw)
		}
	}
	if id, ok := ParseProtocolSessionID("sidexis://open?session=tag%2520value"); !ok || id != "tag%20value" {
		t.Fatal(id, ok)
	}
}

func TestResolveExplorerCommand(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "sample.jsonl")
	if err := os.WriteFile(filePath, []byte("{}\n"), 0o600); err != nil {
		t.Fatalf("写入测试文件失败: %v", err)
	}

	args, err := ResolveExplorerCommand(filePath)
	if err != nil || len(args) != 1 || args[0] != "/select,"+filePath {
		t.Fatalf("文件定位参数异常: args=%v err=%v", args, err)
	}

	dirArgs, err := ResolveExplorerCommand(dir)
	if err != nil || len(dirArgs) != 1 || dirArgs[0] != dir {
		t.Fatalf("目录定位参数异常: args=%v err=%v", dirArgs, err)
	}

	missingFile := filepath.Join(dir, "deleted.jsonl")
	fallbackArgs, err := ResolveExplorerCommand(missingFile)
	if err != nil || len(fallbackArgs) != 1 || fallbackArgs[0] != dir {
		t.Fatalf("缺失文件回退父目录失败: args=%v err=%v", fallbackArgs, err)
	}
}

func TestTrayHostLifecycleCleanShutdown(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	host, err := StartTrayHost(ctx, TrayState{
		Tooltip: "Sidexis Unit Test",
	}, "", TrayCallbacks{})
	if err != nil {
		t.Fatalf("启动隐藏托盘消息循环失败: %v", err)
	}

	host.UpdateState(TrayState{
		Collapsed:   true,
		AlwaysOnTop: true,
		Tooltip:     "Sidexis Updated",
	})

	cancel()
	done := make(chan struct{})
	go func() {
		host.Close()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatalf("托盘消息循环未能在上下文取消后及时退出")
	}
}
