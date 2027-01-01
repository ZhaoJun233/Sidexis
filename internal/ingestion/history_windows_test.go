package ingestion

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestHistoryDirectoryIsolation(t *testing.T) {
	base, outside := t.TempDir(), t.TempDir()
	for _, root := range []string{base, outside} {
		dir := filepath.Join(root, "sessions")
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "log.jsonl"), []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	junction := func(link, target string) {
		t.Helper()
		cmd := exec.Command("pwsh", "-NoProfile", "-Command", `New-Item -ItemType Junction -Path $env:LINK -Target $env:TARGET -ErrorAction Stop`)
		cmd.Env = append(os.Environ(), "LINK="+link, "TARGET="+target)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
	}
	link := filepath.Join(t.TempDir(), "source")
	junction(link, base)
	root := filepath.Join(base, "sessions")
	junction(filepath.Join(root, "escape"), filepath.Join(outside, "sessions"))
	d, err := OpenHistoryDirectory(link, "sessions")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	f, err := d.Open("log.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{`..\log.jsonl`, `escape\log.jsonl`, filepath.Join(outside, "sessions", "log.jsonl"), `log.jsonl:stream`, "escape", "."} {
		if f, err := d.Open(path); err == nil {
			f.Close()
			t.Fatalf("不应打开 %s", path)
		}
	}
	if err := os.Rename(root, root+"-moved"); err != nil {
		t.Fatal(err)
	}
	junction(root, filepath.Join(outside, "sessions"))
	if f, err := d.Open("log.jsonl"); err == nil {
		f.Close()
		t.Fatal("已移走的根仍可读取")
	}
	if err := d.Verify(); err == nil {
		t.Fatal("未拒绝根替换")
	}
	if other, err := OpenHistoryDirectory(link, "sessions"); err == nil {
		other.Close()
		t.Fatal("接受了重解析点根")
	} else if errors.Is(err, os.ErrNotExist) {
		t.Fatal("链接被当成未初始化目录")
	}
}
