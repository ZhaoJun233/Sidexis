package ingestion

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"unsafe"

	"golang.org/x/sys/windows"
)

// HistoryDirectory 将一次扫描固定到已打开的目录，不按文件重新解析绝对路径。
type HistoryDirectory struct {
	base, subdir string
	physical     string
	root         *os.File
	baseID       windows.ByHandleFileInformation
	rootID       windows.ByHandleFileInformation
}

// OpenHistoryDirectory 允许配置根为联接，但不跟随其下的重解析点。
func OpenHistoryDirectory(base, subdir string) (*HistoryDirectory, error) {
	p, err := windows.UTF16PtrFromString(base)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(p, windows.FILE_GENERIC_READ, historyShare, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: base, Err: err}
	}
	var baseID windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &baseID); err != nil || baseID.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 {
		windows.CloseHandle(h)
		if err == nil {
			err = os.ErrPermission
		}
		return nil, &os.PathError{Op: "stat", Path: base, Err: err}
	}
	physical, err := finalHandlePath(h)
	if err != nil {
		windows.CloseHandle(h)
		return nil, err
	}
	if subdir == "" {
		return &HistoryDirectory{base: base, physical: physical, root: os.NewFile(uintptr(h), base), baseID: baseID, rootID: baseID}, nil
	}
	defer windows.CloseHandle(h)
	root, id, err := openHistoryEntry(h, base, filepath.FromSlash(subdir), physical, true)
	if err != nil {
		return nil, err
	}
	return &HistoryDirectory{base: base, subdir: subdir, physical: filepath.Join(physical, subdir), root: root, baseID: baseID, rootID: id}, nil
}

const historyShare = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE

func openHistoryEntry(root windows.Handle, dir, rel, physical string, directory bool) (*os.File, windows.ByHandleFileInformation, error) {
	var id windows.ByHandleFileInformation
	path := filepath.Join(dir, rel)
	fail := func(err error) (*os.File, windows.ByHandleFileInformation, error) {
		return nil, id, &os.PathError{Op: "openat", Path: path, Err: err}
	}
	if !filepath.IsLocal(rel) || filepath.Clean(rel) != rel || rel == "." {
		return fail(os.ErrPermission)
	}
	name, err := windows.NewNTUnicodeString(rel)
	if err != nil {
		return fail(err)
	}
	attrs := windows.OBJECT_ATTRIBUTES{RootDirectory: root, ObjectName: name, Attributes: windows.OBJ_CASE_INSENSITIVE | windows.OBJ_DONT_REPARSE}
	attrs.Length = uint32(unsafe.Sizeof(attrs))
	options := uint32(windows.FILE_SYNCHRONOUS_IO_NONALERT | windows.FILE_NON_DIRECTORY_FILE)
	if directory {
		options = windows.FILE_SYNCHRONOUS_IO_NONALERT | windows.FILE_DIRECTORY_FILE
	}
	var handle windows.Handle
	if err := windows.NtCreateFile(&handle, windows.FILE_GENERIC_READ, &attrs, &windows.IO_STATUS_BLOCK{}, nil, 0, historyShare, windows.FILE_OPEN, options, 0, 0); err != nil {
		if status, ok := err.(windows.NTStatus); ok {
			if status == windows.STATUS_REPARSE_POINT_ENCOUNTERED {
				return fail(os.ErrPermission)
			}
			err = status.Errno()
		}
		return fail(err)
	}
	// 校验实际打开的句柄，而不是枚举时的路径属性。
	err = windows.GetFileInformationByHandle(handle, &id)
	if err != nil || id.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || (id.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0) != directory {
		windows.CloseHandle(handle)
		if err == nil {
			err = os.ErrPermission
		}
		return fail(err)
	}
	target, err := finalHandlePath(handle)
	if err != nil || !under(physical, target) {
		windows.CloseHandle(handle)
		if err == nil {
			err = os.ErrPermission
		}
		return fail(err)
	}
	return os.NewFile(uintptr(handle), path), id, nil
}

func (d *HistoryDirectory) Close() error { return d.root.Close() }

// Open 按扫描根的相对路径打开普通文件。
func (d *HistoryDirectory) Open(rel string) (*os.File, error) {
	file, _, err := openHistoryEntry(windows.Handle(d.root.Fd()), d.root.Name(), rel, d.physical, false)
	return file, err
}

// Walk 按字典序枚举，不跟随链接；visit 的路径相对于扫描根。
func (d *HistoryDirectory) Walk(ctx context.Context, visit func(string, fs.DirEntry, func() (*os.File, error)) error, flush func() error) error {
	var walk func(*os.File, string) error
	walk = func(dir *os.File, rel string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		entries, err := dir.ReadDir(-1)
		if err != nil {
			return err
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return err
			}
			path := filepath.Join(rel, entry.Name())
			open := func() (*os.File, error) {
				file, _, err := openHistoryEntry(windows.Handle(dir.Fd()), dir.Name(), entry.Name(), d.physical, false)
				return file, err
			}
			err := visit(path, entry, open)
			if entry.IsDir() && errors.Is(err, fs.SkipDir) {
				continue
			}
			if err != nil {
				return err
			}
			if entry.IsDir() {
				if err := flush(); err != nil {
					return err
				}
				child, id, err := openHistoryEntry(windows.Handle(dir.Fd()), dir.Name(), entry.Name(), d.physical, true)
				if err != nil {
					return err
				}
				if err := errors.Join(walk(child, path), child.Close()); err != nil {
					return err
				}
				current, currentID, err := openHistoryEntry(windows.Handle(dir.Fd()), dir.Name(), entry.Name(), d.physical, true)
				if err != nil {
					return err
				}
				if err := verifyHistoryDirectory(current, id, currentID); err != nil {
					return err
				}
			}
		}
		return flush()
	}
	return walk(d.root, "")
}

// Verify 拒绝发布期间配置根或日志目录换代的扫描结果。
func (d *HistoryDirectory) Verify() error {
	current, err := OpenHistoryDirectory(d.base, d.subdir)
	if err != nil {
		return err
	}
	if !sameHistoryDirectory(d.baseID, current.baseID) {
		return errors.Join(&os.PathError{Op: "validate", Path: d.base, Err: os.ErrPermission}, current.Close())
	}
	return verifyHistoryDirectory(current.root, d.rootID, current.rootID)
}

func verifyHistoryDirectory(file *os.File, expected, actual windows.ByHandleFileInformation) error {
	var err error
	if !sameHistoryDirectory(expected, actual) {
		err = &os.PathError{Op: "validate", Path: file.Name(), Err: os.ErrPermission}
	}
	return errors.Join(err, file.Close())
}

func sameHistoryDirectory(a, b windows.ByHandleFileInformation) bool {
	return a.VolumeSerialNumber == b.VolumeSerialNumber && a.FileIndexHigh == b.FileIndexHigh && a.FileIndexLow == b.FileIndexLow
}
