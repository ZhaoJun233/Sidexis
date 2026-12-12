package ingestion

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFileTailerLongLineAndPartialBuffer(t *testing.T) {
	dir := t.TempDir()
	fp := filepath.Join(dir, "session.jsonl")

	// 写入带 UTF-8 BOM 的超长行（>300KB）和未换行的半行数据
	longPayload := strings.Repeat("x", 320*1024)
	firstLine := `{"type":"tool_result","content":"` + longPayload + `"}`
	halfStart := `{"type":"assistant","partial":`

	var initial bytes.Buffer
	initial.Write(utf8BOM)
	initial.WriteString(firstLine)
	initial.WriteByte('\n')
	initial.WriteString(halfStart)

	if err := os.WriteFile(fp, initial.Bytes(), 0o644); err != nil {
		t.Fatalf("写入初始测试日志失败: %v", err)
	}

	tailer := NewFileTailer(fp)
	lines, err := tailer.ReadNewLines()
	if err != nil {
		t.Fatalf("读取超长行失败: %v", err)
	}
	if len(lines) != 1 {
		t.Fatalf("期望仅消费 1 条完整行（半行应保留），实际 %d", len(lines))
	}
	if string(lines[0]) != firstLine {
		t.Fatalf("超长行内容或 BOM 剥离不匹配，实际长度 %d，期望 %d", len(lines[0]), len(firstLine))
	}

	// 追加补齐半行结尾与换行符
	f, err := os.OpenFile(fp, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatalf("追加写入打开失败: %v", err)
	}
	if _, err := f.WriteString("true}\n"); err != nil {
		f.Close()
		t.Fatalf("追加写入失败: %v", err)
	}
	f.Close()

	lines2, err := tailer.ReadNewLines()
	if err != nil {
		t.Fatalf("二次增量读取失败: %v", err)
	}
	if len(lines2) != 1 || string(lines2[0]) != `{"type":"assistant","partial":true}` {
		t.Fatalf("半行补齐后结果不符预期: %q", lines2)
	}

	// 再次读取无新增内容
	lines3, err := tailer.ReadNewLines()
	if err != nil || len(lines3) != 0 {
		t.Fatalf("无新增写入时应返回空切片: lines=%d err=%v", len(lines3), err)
	}
}

func TestFileTailerOver1MBAndTruncationReset(t *testing.T) {
	dir := t.TempDir()
	fp := filepath.Join(dir, "huge.jsonl")

	megaLine := `{"blob":"` + strings.Repeat("A", 1_100_000) + `"}`
	if err := os.WriteFile(fp, []byte(megaLine+"\n"), 0o644); err != nil {
		t.Fatalf("写入 1MB+ 行失败: %v", err)
	}

	tailer := NewFileTailer(fp)
	lines, err := tailer.ReadNewLines()
	if err != nil {
		t.Fatalf("读取 1MB+ 行失败: %v", err)
	}
	if len(lines) != 1 || len(lines[0]) != len(megaLine) {
		t.Fatalf("1MB+ 行读取长度异常: got=%d want=%d", len(lines[0]), len(megaLine))
	}

	// 模拟文件截断重开
	shortLine := `{"rotated":true}`
	if err := os.WriteFile(fp, []byte(shortLine+"\n"), 0o644); err != nil {
		t.Fatalf("截断覆盖写入失败: %v", err)
	}

	linesAfter, err := tailer.ReadNewLines()
	if err != nil {
		t.Fatalf("截断重读失败: %v", err)
	}
	if len(linesAfter) != 1 || string(linesAfter[0]) != shortLine {
		t.Fatalf("截断后未归零重读: %q", linesAfter)
	}
}
