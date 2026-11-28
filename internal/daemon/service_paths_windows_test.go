//go:build windows

package daemon

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// Directory junction creation does not require symlink privilege or SCM access.
// All targets and links belong to this test's temporary directory.
func createServiceTestJunction(t *testing.T, link, target string) {
	t.Helper()
	if err := os.Mkdir(link, 0700); err != nil {
		t.Fatal(err)
	}
	name, err := windows.UTF16PtrFromString(link)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(handle)
	substitute, err := windows.UTF16FromString(`\??\` + target)
	if err != nil {
		t.Fatal(err)
	}
	printName, err := windows.UTF16FromString(target)
	if err != nil {
		t.Fatal(err)
	}
	paths := append(substitute, printName...)
	buffer := make([]byte, 16+2*len(paths))
	binary.LittleEndian.PutUint32(buffer, windows.IO_REPARSE_TAG_MOUNT_POINT)
	binary.LittleEndian.PutUint16(buffer[4:], uint16(len(buffer)-8))
	binary.LittleEndian.PutUint16(buffer[10:], uint16(2*(len(substitute)-1)))
	binary.LittleEndian.PutUint16(buffer[12:], uint16(2*len(substitute)))
	binary.LittleEndian.PutUint16(buffer[14:], uint16(2*(len(printName)-1)))
	for i, char := range paths {
		binary.LittleEndian.PutUint16(buffer[16+2*i:], char)
	}
	var returned uint32
	if err := windows.DeviceIoControl(handle, windows.FSCTL_SET_REPARSE_POINT, &buffer[0], uint32(len(buffer)), nil, 0, &returned, nil); err != nil {
		t.Fatal(err)
	}
}

func servicePathFixture(t *testing.T) (string, string) {
	t.Helper()
	root := t.TempDir()
	bin := filepath.Join(root, "实际 程序", "child")
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(bin, "oih.exe")
	if err := os.WriteFile(exe, []byte("inert executable fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	return root, exe
}

func TestWindowsServiceRejectsIntermediateJunction(t *testing.T) {
	root, exe := servicePathFixture(t)
	alias := filepath.Join(root, "数据 别名")
	createServiceTestJunction(t, alias, filepath.Dir(filepath.Dir(exe)))
	aliasedDir := filepath.Join(alias, "child")
	if got, err := os.ReadFile(filepath.Join(aliasedDir, "oih.exe")); err != nil || string(got) != "inert executable fixture" {
		t.Fatalf("junction fixture does not alias executable: %v", err)
	}
	for _, cfg := range []installConfig{
		{ExecPath: exe, DataDir: aliasedDir, Listen: "127.0.0.1:9800"},
		{ExecPath: filepath.Join(aliasedDir, "oih.exe"), DataDir: filepath.Dir(exe), Listen: "127.0.0.1:9800"},
	} {
		if _, _, err := windowsServiceConfig(cfg); err == nil {
			t.Errorf("accepted real executable inside service-writable data via junction: %+v", cfg)
		}
	}
}

func TestWindowsServicePinsCanonicalDataArguments(t *testing.T) {
	root, exe := servicePathFixture(t)
	physical := filepath.Join(root, "实际 数据")
	if err := os.Mkdir(physical, 0700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(root, "数据 别名")
	createServiceTestJunction(t, alias, physical)
	canonicalPhysical, err := resolveServicePath(physical, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"", filepath.Join("待创建", "子目录")} {
		_, args, err := windowsServiceConfig(installConfig{ExecPath: exe, DataDir: filepath.Join(alias, suffix), Listen: "127.0.0.1:9800"})
		if err != nil {
			t.Fatal(err)
		}
		want := filepath.Join(canonicalPhysical, suffix)
		if args[1] != want || args[5] != filepath.Join(want, "openilink.db") {
			t.Errorf("service arguments retain junction alias instead of canonical target: %#v", args)
		}
	}
}

func TestWindowsServiceRevalidatesCreatedData(t *testing.T) {
	root, exe := servicePathFixture(t)
	parent := filepath.Join(root, "new-data")
	cfg := installConfig{ExecPath: exe, DataDir: filepath.Join(parent, "child"), Listen: "127.0.0.1:9800"}
	if _, _, err := windowsServiceConfig(cfg); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cfg.DataDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(parent, parent+"-original"); err != nil {
		t.Fatal(err)
	}
	createServiceTestJunction(t, parent, filepath.Dir(filepath.Dir(exe)))
	if _, _, err := windowsServiceConfig(cfg); err == nil {
		t.Fatal("post-MkdirAll validation accepted substituted data parent pointing at executable")
	}
}

func TestWindowsServicePinnedPathsPreventSubstitution(t *testing.T) {
	root, exe := servicePathFixture(t)
	data := filepath.Join(root, "data-parent", "data")
	if err := os.MkdirAll(data, 0700); err != nil {
		t.Fatal(err)
	}
	cfg, err := canonicalWindowsInstallConfig(installConfig{ExecPath: exe, DataDir: data, Listen: "127.0.0.1:9800"})
	if err != nil {
		t.Fatal(err)
	}
	paths, err := pinServicePaths(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer paths.Close()
	for _, path := range []string{data, filepath.Dir(data), filepath.Dir(exe), exe} {
		err := os.Rename(path, path+"-swapped")
		if err == nil {
			os.Rename(path+"-swapped", path)
			t.Fatalf("pinned service path can be renamed during registration/ACL setup: %s", path)
		}
		if !errors.Is(err, windows.ERROR_SHARING_VIOLATION) && !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			t.Fatalf("unexpected rename failure for %s: %v", path, err)
		}
	}
	resolved, err := finalServicePath(paths.data)
	if err != nil || resolved != cfg.DataDir {
		t.Fatalf("ACL handle is not pinned canonical data directory: %s, %v", resolved, err)
	}
}

func TestWindowsServiceUninstallExecutableJunctionAlias(t *testing.T) {
	root, exe := servicePathFixture(t)
	alias := filepath.Join(root, "卸载 程序别名")
	createServiceTestJunction(t, alias, filepath.Dir(filepath.Dir(exe)))
	installed, err := canonicalWindowsInstallConfig(installConfig{ExecPath: exe, DataDir: filepath.Join(root, "数据"), Listen: "127.0.0.1:9800"})
	if err != nil {
		t.Fatal(err)
	}
	// Uninstall resolves os.Executable with this same helper before comparing
	// it to the canonical executable stored in SCM's command line.
	uninstallExe, err := resolveServicePath(filepath.Join(alias, "child", "oih.exe"), false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.EqualFold(uninstallExe, installed.ExecPath) {
		t.Fatalf("junction-launched uninstall is falsely treated as another executable: %s != %s", uninstallExe, installed.ExecPath)
	}
}
