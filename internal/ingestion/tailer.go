package ingestion

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"errors"
	"hash"
	"io"
	"os"
	"sync"
)

var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

// FileTailer 按字节偏移增量读取单个 JSONL 文件，支持超长行、半行缓冲与截断归零
type FileTailer struct {
	mu         sync.Mutex
	previous   os.FileInfo
	prefix     []byte
	consumed   hash.Hash
	path       string
	offset     int64
	bomChecked bool
}

// NewFileTailer 为指定文件路径创建增量读取器
func NewFileTailer(path string) *FileTailer {
	return &FileTailer{path: path}
}

// Offset 返回当前已安全消费的字节偏移（仅在读到完整换行后前进）
func (t *FileTailer) Offset() int64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.offset
}

// Reset 重置偏移量，下次读取将从文件开头重新消费
func (t *FileTailer) Reset() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.reset()
}
func (t *FileTailer) reset() {
	t.previous = nil
	t.prefix = nil
	t.consumed = nil
	t.offset = 0
	t.bomChecked = false
}

// ReadNewLines 以只读方式打开文件并消费自上次偏移以来的所有完整行，未换行的半行保留待下次读取
func (t *FileTailer) ReadNewLines() ([][]byte, error) {
	lines, _, err := t.ReadBatch("")
	return lines, err
}

func (t *FileTailer) ReadBatch(root string) ([][]byte, bool, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	var f *os.File
	var err error
	if root == "" {
		f, err = os.Open(t.path)
	} else {
		f, err = OpenLog(root, t.path)
	}
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil, false, err
	}

	prefix := make([]byte, min(info.Size(), 4096))
	if _, err := io.ReadFull(f, prefix); err != nil {
		return nil, false, err
	}
	rotated := t.previous != nil && (!os.SameFile(t.previous, info) || info.Size() < t.previous.Size() || info.Size() < t.offset || !bytes.HasPrefix(prefix, t.prefix))
	if !rotated && t.offset > 0 {
		digest := sha256.New()
		if _, err := io.CopyN(digest, io.NewSectionReader(f, 0, t.offset), t.offset); err != nil {
			return nil, false, err
		}
		rotated = !bytes.Equal(digest.Sum(nil), t.consumed.Sum(nil))
	}
	if rotated {
		t.reset()
	}
	if t.consumed == nil {
		t.consumed = sha256.New()
	}
	t.previous, t.prefix = info, prefix
	lines, err := t.consume(f, info)
	return lines, rotated, err
}

func (t *FileTailer) consume(f *os.File, info os.FileInfo) ([][]byte, error) {
	if info.Size() == t.offset {
		return nil, nil
	}

	if _, err := f.Seek(t.offset, io.SeekStart); err != nil {
		return nil, err
	}

	// 必须使用 bufio.Reader.ReadBytes('\n')，禁止使用 64KB 单行上限的 bufio.Scanner
	reader := bufio.NewReaderSize(f, 64*1024)
	var lines [][]byte

	for {
		chunk, readErr := reader.ReadBytes('\n')
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				// 遇到未换行的半行数据：不推进 offset，等待后续写入补齐换行符
				break
			}
			return lines, readErr
		}

		// 完整消费到 '\n' 后才前进字节偏移
		t.consumed.Write(chunk)
		t.offset += int64(len(chunk))

		line := bytes.TrimRight(chunk, "\r\n")
		if !t.bomChecked {
			t.bomChecked = true
			line = bytes.TrimPrefix(line, utf8BOM)
		}
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}

		// 复制切片防止复用底层缓冲造成数据覆盖
		copied := make([]byte, len(line))
		copy(copied, line)
		lines = append(lines, copied)
	}

	return lines, nil
}

// TailPool 管理多个文件的增量读取器，按路径复用字节偏移
type TailPool struct {
	mu      sync.Mutex
	tailers map[string]*FileTailer
}

// NewTailPool 创建多文件增量读取池
func NewTailPool() *TailPool {
	return &TailPool{
		tailers: make(map[string]*FileTailer),
	}
}

// ReadNewLines 读取指定路径的新增完整行
func (p *TailPool) ReadNewLines(path string) ([][]byte, error) {
	lines, _, err := p.ReadBatch("", path)
	return lines, err
}
func (p *TailPool) ReadBatch(root, path string) ([][]byte, bool, error) {
	p.mu.Lock()
	tailer, ok := p.tailers[path]
	if !ok {
		tailer = NewFileTailer(path)
		p.tailers[path] = tailer
	}
	p.mu.Unlock()

	return tailer.ReadBatch(root)
}

// Remove 移除已不再追踪的文件读取状态
func (p *TailPool) Remove(path string) {
	p.mu.Lock()
	delete(p.tailers, path)
	p.mu.Unlock()
}
