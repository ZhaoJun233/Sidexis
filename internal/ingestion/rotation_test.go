package ingestion

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConsumedRegionRotation(t *testing.T) {
	prefix := strings.Repeat("{}\n", 1400)
	for _, replacement := range []string{"bbb\n", "bbbbbbb\n", "bbb\n" + prefix} {
		root := t.TempDir()
		path := filepath.Join(root, "log.jsonl")
		tail := NewFileTailer(path)
		suffix := ""
		if strings.HasSuffix(replacement, prefix) {
			suffix = prefix
		}
		for index, content := range []string{prefix + "aaa\n" + suffix, prefix + replacement, prefix + replacement + "append\npart", prefix + replacement + "append\npartial\n"} {
			if index < 2 {
				if err := os.WriteFile(path, []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
			} else {
				file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
				if err != nil {
					t.Fatal(err)
				}
				_, err = file.WriteString(content[tail.previous.Size():])
				if closeErr := file.Close(); err != nil || closeErr != nil {
					t.Fatal(err, closeErr)
				}
			}
			lines, rotated, err := tail.ReadBatch(root)
			if err != nil || rotated != (index == 1) {
				t.Fatal(index, rotated, err)
			}
			if index == 1 && (len(lines) != strings.Count(content, "\n") || string(lines[1400]) != strings.Split(replacement, "\n")[0]) {
				t.Fatal("新代数据不完整")
			}
			if index >= 2 && (len(lines) != 1 || string(lines[0]) != []string{"append", "partial"}[index-2]) {
				t.Fatal("普通追加或半行被误读")
			}
		}
	}
}
