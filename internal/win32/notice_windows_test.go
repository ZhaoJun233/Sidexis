package win32

import "testing"

func TestNoticeAppearance(t *testing.T) {
	if noticeColor(0x142137) != 0x372114 {
		t.Fatal("颜色通道顺序错误")
	}
	for _, light := range []bool{false, true} {
		var previous uintptr = 256
		for _, mode := range []string{"solid", "acrylic", "glass"} {
			style := NoticeStyle{Light: light, Backdrop: mode}
			c := style.colors()
			if (c.title < c.background) != light || (c.body < c.background) != light || (c.accent < c.background) != light {
				t.Fatal("主题颜色方向不一致", style)
			}
			if c.opacity >= previous || (mode == "solid") != (c.opacity == 255 && c.blur == 0) {
				t.Fatal("背景透明度错误", style)
			}
			previous = c.opacity
			p := noticeWindow{palette: c}
			for i := 1; i <= 12; i++ {
				before := p.alpha()
				p.ticks = i
				if p.alpha() >= before {
					t.Fatal("淡出时透明度反弹", style)
				}
			}
			if p.alpha() != 0 {
				t.Fatal("淡出未完成")
			}
		}
	}
	if (NoticeStyle{}).colors() != (NoticeStyle{Backdrop: "acrylic"}).colors() {
		t.Fatal("缺省外观应与页面一致")
	}
}

func TestNoticeContentAndTarget(t *testing.T) {
	n, err := parseNotice(`<toast launch="sidexis://session/mock-1"><visual><binding><text>提示 &amp; 标题</text><text>&lt;正文&gt;</text></binding></visual></toast>`)
	if err != nil || n.title != "提示 & 标题" || n.body != "<正文>" || n.session != "mock-1" {
		t.Fatal(n, err)
	}
	if _, err := parseNotice(`<toast/>`); err == nil {
		t.Fatal("应拒绝不完整通知")
	}
}

func TestFloatingWindowRestore(t *testing.T) {
	old := WorkArea{-2200, -440, -100, 1220}
	x, y := old.Relative(WorkArea{-1080, 1200, 120, 1500})
	if x != 1 || y != 1 {
		t.Fatal(x, y)
	}
	for _, dpi := range []uint32{96, 120, 144, 192} {
		w := WorkArea{-100, 12, 1600, 970}
		for _, pill := range []bool{false, true} {
			d := CalcDockRect(w, dpi, pill, "right", 0)
			d.Restore(w, x, y)
			if d.ScreenX+d.PhysicalWidth != w.Right || d.ScreenY+d.PhysicalHeight != w.Bottom {
				t.Fatal(d)
			}
		}
	}
}
