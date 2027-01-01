package win32

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ZhaoJun233/sidexis/internal/domain"
	"golang.org/x/sys/windows/registry"
)

func TestAutoStartOwnership(t *testing.T) {
	const exe = `C:\安装 目录\Sidexis.exe`
	const quoted = `"` + exe + `"`
	for _, tc := range []struct {
		value string
		err   error
		want  domain.AutoStartState
	}{
		{quoted, nil, domain.AutoStartOwned},
		{`"C:\安装 目录\ſidexis.exe"`, nil, domain.AutoStartConflict},
		{`"C:\安装 目录\ßidexis.exe"`, nil, domain.AutoStartConflict},
		{`"C:\安装 目录\ẞidexis.exe"`, nil, domain.AutoStartConflict},
		{`"C:\安装 目录\Sıdexis.exe"`, nil, domain.AutoStartConflict},
		{`"C:\安装 目录\Sİdexis.exe"`, nil, domain.AutoStartConflict},
		{`"C:\安装 目录\Side​xis.exe"`, nil, domain.AutoStartConflict},
		{strings.ToUpper(quoted), nil, domain.AutoStartOwned},
		{exe, nil, domain.AutoStartConflict},
		{"", nil, domain.AutoStartAbsent},
		{" " + quoted, nil, domain.AutoStartConflict},
		{quoted + " ", nil, domain.AutoStartConflict},
		{`"C:/安装 目录/Sidexis.exe"`, nil, domain.AutoStartConflict},
		{`"C:\安装 目录/Sidexis.exe"`, nil, domain.AutoStartConflict},
		{"", registry.ErrNotExist, domain.AutoStartAbsent},
		{`"D:\Portable\sidexis.exe"`, nil, domain.AutoStartConflict},
		{quoted + " --mock", nil, domain.AutoStartConflict},
		{"", errors.New("拒绝访问"), domain.AutoStartUnreadable},
	} {
		key := &memoryRun{value: tc.value, err: tc.err}
		if got := readAutoStart(key, exe); got != tc.want {
			t.Fatal(tc, got)
		}
		err := changeAutoStart(key, false, exe)
		wantDeletes := 0
		if tc.want == domain.AutoStartOwned {
			wantDeletes = 1
		}
		if (err != nil) != tc.want.ReadOnly() || key.writes != 0 || key.deletes != wantDeletes {
			t.Fatal(tc, key, err)
		}
		if tc.want.ReadOnly() && (changeAutoStart(key, true, exe) == nil || key.writes != 0 || key.deletes != 0) {
			t.Fatal(tc, key)
		}
	}
}

type memoryRun struct {
	value           string
	err             error
	writes, deletes int
}

func (k *memoryRun) GetStringValue(string) (string, uint32, error) { return k.value, 0, k.err }
func (k *memoryRun) SetStringValue(string, string) error           { k.writes++; return nil }
func (k *memoryRun) DeleteValue(string) error                      { k.deletes++; return nil }

func TestAutoStartDistinctFiles(t *testing.T) {
	dir := t.TempDir()
	create := func(name string) os.FileInfo {
		path := filepath.Join(dir, name)
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			t.Fatal(err)
		}
		if err = f.Close(); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return info
	}
	a, b := create("Sidexis.exe"), create("ſidexis.exe")
	key := &memoryRun{value: `"` + filepath.Join(dir, b.Name()) + `"`}
	if os.SameFile(a, b) || changeAutoStart(key, false, filepath.Join(dir, a.Name())) == nil || key.deletes != 0 {
		t.Fatal(a, b, key)
	}
}

func TestSetupRunOwnershipContract(t *testing.T) {
	data, err := os.ReadFile("../../build/windows/setup.nsi")
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for condition, count := range map[string]int{
		`!define RUNKEY "` + AutoStartRegistryPath + `"`:                     1,
		`ReadRegStr $0 HKCU "${RUNKEY}" ` + AutoStartValueName:               2,
		`!insertmacro CheckRun $0`:                                           2,
		`!insertmacro CheckRun $OldRun`:                                      1,
		`kernel32::CompareStringOrdinal`:                                     1,
		`${AndIf} $R9 != 2`:                                                  1,
		`${AndIf} $R9 == 2`:                                                  1,
		`${AndIf} $OldRun == ""`:                                             1,
		`WriteRegStr HKCU "${RUNKEY}" ` + AutoStartValueName + ` '"${EXE}"'`: 1,
	} {
		if strings.Count(text, condition) != count {
			t.Errorf("安装器启动项契约已变化：%s", condition)
		}
	}
}
