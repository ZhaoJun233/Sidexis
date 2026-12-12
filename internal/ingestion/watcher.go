package ingestion

import (
	"context"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/fsnotify/fsnotify"
	"golang.org/x/sys/windows"
)

// DefaultPollInterval 是 fsnotify 之外的 2 秒兜底目录扫描间隔
const DefaultPollInterval = 2 * time.Second

// WatchEvent 表示某个受监控文件被初次发现或发生内容变更
type WatchEvent struct {
	Initial bool
	Path    string
	ModTime time.Time
	Size    int64
}

// WatcherOptions 配置符号链接感知目录监听器
type WatcherOptions struct {
	RootDir      string
	PollInterval time.Duration
	// SkipDir 返回 true 时跳过该目录及其子目录（例如跳过 ~/.claude/transcripts）
	SkipDir func(relPath string) bool
	// MatchFile 返回 true 时纳入监控并派发 WatchEvent
	MatchFile func(relPath string) bool
}

// ResolveRealPath 在监听目录前解析符号链接与跨盘 Junction，防止 Windows fsnotify 静默漏事件
func ResolveRealPath(path string) (string, error) {
	if path == "" {
		return "", nil
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return filepath.Clean(resolved), nil
	}
	// Windows 嵌套跨盘 Junction 场景下 EvalSymlinks 可能返回路径不存在，回退调用 Win32 GetFinalPathNameByHandle
	if resolved, err := resolveFinalPathWin32(path); err == nil && resolved != "" {
		return filepath.Clean(resolved), nil
	} else {
		return filepath.Clean(path), err
	}
}

func resolveFinalPathWin32(path string) (string, error) {
	p16, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	handle, err := windows.CreateFile(
		p16,
		0,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS,
		0,
	)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(handle)

	return finalHandlePath(handle)
}

func finalHandlePath(handle windows.Handle) (string, error) {
	buf := make([]uint16, 32768)
	n, err := windows.GetFinalPathNameByHandle(handle, &buf[0], uint32(len(buf)), 0)
	if err != nil {
		return "", err
	}
	if n >= uint32(len(buf)) {
		return "", os.ErrInvalid
	}
	final := windows.UTF16ToString(buf[:n])
	// 去除 Win32 扩展路径前缀 \\?\ 或 \\?\UNC\
	if strings.HasPrefix(final, `\\?\UNC\`) {
		final = `\\` + strings.TrimPrefix(final, `\\?\UNC\`)
	} else {
		final = strings.TrimPrefix(final, `\\?\`)
	}
	return final, nil
}

// Watcher 结合 EvalSymlinks + fsnotify + 定时兜底扫描，稳定发现新增目录与文件变更
type Watcher struct {
	opts WatcherOptions
}

// NewWatcher 创建目录监听器实例
func NewWatcher(opts WatcherOptions) *Watcher {
	if opts.PollInterval <= 0 {
		opts.PollInterval = DefaultPollInterval
	}
	return &Watcher{opts: opts}
}

type fileFingerprint struct {
	modTime int64
	size    int64
}

// Run 启动监听主循环，直至 ctx 取消后按序释放 fsnotify 句柄
func (w *Watcher) Run(ctx context.Context, out chan<- WatchEvent) error {
	fsw, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	defer fsw.Close()

	watchedDirs := make(map[string]struct{})
	seenFiles := make(map[string]fileFingerprint)
	realRoot := ""

	initial := true
	syncTree := func() {
		resolved, err := ResolveRealPath(w.opts.RootDir)
		if err != nil || resolved == "" {
			return
		}
		info, statErr := os.Stat(resolved)
		if statErr != nil || !info.IsDir() {
			return
		}
		realRoot = resolved

		_ = filepath.WalkDir(realRoot, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return nil
			}
			rel, relErr := filepath.Rel(realRoot, path)
			if relErr != nil {
				return nil
			}
			relSlash := filepath.ToSlash(rel)

			if d.IsDir() {
				if relSlash != "." && (!WithinRoot(realRoot, path, true) || w.opts.SkipDir != nil && w.opts.SkipDir(relSlash)) {
					return filepath.SkipDir
				}
				if _, ok := watchedDirs[path]; !ok {
					if addErr := fsw.Add(path); addErr == nil {
						watchedDirs[path] = struct{}{}
					}
				}
				return nil
			}

			if w.opts.MatchFile != nil && !w.opts.MatchFile(relSlash) {
				return nil
			}
			fi, fiErr := d.Info()
			if fiErr != nil || !fi.Mode().IsRegular() || !WithinRoot(realRoot, path, false) {
				return nil
			}
			fp := fileFingerprint{modTime: fi.ModTime().UnixNano(), size: fi.Size()}
			if prev, ok := seenFiles[path]; !ok || prev != fp {
				seenFiles[path] = fp
				emitWatchEvent(ctx, out, WatchEvent{
					Initial: initial, Path: path,
					ModTime: fi.ModTime(),
					Size:    fi.Size(),
				})
			}
			return nil
		})
	}

	// 启动时先执行一次全量索引与目录挂载
	syncTree()

	initial = false
	ticker := time.NewTicker(w.opts.PollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil

		case ev, ok := <-fsw.Events:
			if !ok {
				return nil
			}
			if realRoot == "" {
				syncTree()
				continue
			}
			path := filepath.Clean(ev.Name)
			rel, relErr := filepath.Rel(realRoot, path)
			if relErr != nil || strings.HasPrefix(rel, "..") {
				continue
			}
			relSlash := filepath.ToSlash(rel)

			if ev.Op&(fsnotify.Create|fsnotify.Rename) != 0 {
				if fi, statErr := os.Stat(path); statErr == nil && fi.IsDir() {
					if w.opts.SkipDir == nil || !w.opts.SkipDir(relSlash) {
						syncTree()
					}
					continue
				}
			}

			if ev.Op&(fsnotify.Write|fsnotify.Create|fsnotify.Rename) != 0 {
				if w.opts.MatchFile != nil && !w.opts.MatchFile(relSlash) {
					continue
				}
				fi, statErr := os.Stat(path)
				if statErr != nil || fi.IsDir() || !WithinRoot(realRoot, path, false) {
					continue
				}
				fp := fileFingerprint{modTime: fi.ModTime().UnixNano(), size: fi.Size()}
				seenFiles[path] = fp
				emitWatchEvent(ctx, out, WatchEvent{
					Initial: initial, Path: path,
					ModTime: fi.ModTime(),
					Size:    fi.Size(),
				})
			}

		case _, ok := <-fsw.Errors:
			if !ok {
				return nil
			}
			// 忽略偶发监听抖动，依赖 2 秒兜底扫描保持一致性

		case <-ticker.C:
			syncTree()
		}
	}
}

func emitWatchEvent(ctx context.Context, out chan<- WatchEvent, ev WatchEvent) {
	select {
	case out <- ev:
	case <-ctx.Done():
	}
}
func under(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(rel)
}

func WithinRoot(root, path string, directory bool) bool {
	info, err := os.Lstat(path)
	if err != nil || (directory && !info.IsDir()) || (!directory && !info.Mode().IsRegular()) {
		return false
	}
	if attr, ok := info.Sys().(*syscall.Win32FileAttributeData); ok && attr.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return false
	}
	physical, err := resolveFinalPathWin32(root)
	if err != nil || root == "" {
		return false
	}
	target, err := resolveFinalPathWin32(path)
	return err == nil && under(physical, target)
}

func OpenLog(root, path string) (*os.File, error) {
	if !WithinRoot(root, path, false) {
		return nil, os.ErrPermission
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	target, err := finalHandlePath(windows.Handle(file.Fd()))
	physical, rootErr := resolveFinalPathWin32(root)
	if err != nil || rootErr != nil || !under(physical, target) {
		file.Close()
		return nil, os.ErrPermission
	}
	return file, nil
}

func ReadLog(root, path string) ([]byte, error) {
	file, err := OpenLog(root, path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(file)
}
