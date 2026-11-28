//go:build windows

package daemon

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
)

// TestWindowsSCMRoundtrip is deliberately opt-in: it temporarily registers the
// production service name, never overwrites an existing registration, and uses
// the real compiled application. Example (in an administrator/CI shell):
//
// $env:OIH_TEST_SCM='1'; $env:OIH_SCM_TEST_EXE='C:\build\oih.exe'
// go test ./internal/daemon -run '^TestWindowsSCMRoundtrip$' -v -count=1
func TestWindowsSCMRoundtrip(t *testing.T) {
	if os.Getenv("OIH_TEST_SCM") != "1" {
		t.Skip("set OIH_TEST_SCM=1 to permit temporary SCM registration")
	}
	// Inspect with query-only rights first, even if creation will be denied.
	m, err := connectSCM(windows.SC_MANAGER_CONNECT)
	if err != nil {
		t.Fatal(err)
	}
	name, _ := windows.UTF16PtrFromString(serviceName)
	h, err := windows.OpenService(m.Handle, name, windows.SERVICE_QUERY_CONFIG|windows.SERVICE_QUERY_STATUS)
	if err == nil {
		windows.CloseServiceHandle(h)
		m.Disconnect()
		t.Fatal("SCM collision: openilink-hub already exists; left it untouched")
	}
	m.Disconnect()
	if !errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		t.Fatalf("inspect service collision: %v", err)
	}
	m, err = connectSCM(windows.SC_MANAGER_CONNECT | windows.SC_MANAGER_CREATE_SERVICE)
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		t.Skipf("SCM lifecycle requires service-management rights; no elevation or registration attempted: %v", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Disconnect() })
	source := os.Getenv("OIH_SCM_TEST_EXE")
	if source == "" || !filepath.IsAbs(source) {
		t.Fatal("OIH_SCM_TEST_EXE must identify a compiled application with an absolute path")
	}
	t.Setenv("SECRET", "")
	contents, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	binDir, dataDir := filepath.Join(root, "应用 程序"), filepath.Join(root, "服务 数据")
	if err := os.MkdirAll(binDir, 0700); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(binDir, "oih.exe")
	if err := os.WriteFile(exe, contents, 0700); err != nil {
		t.Fatal(err)
	}
	expected, err := canonicalWindowsInstallConfig(installConfig{ExecPath: exe, DataDir: dataDir, Listen: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	if err := installWindows(installConfig{ExecPath: exe, DataDir: dataDir, Listen: "127.0.0.1:0"}); err != nil {
		t.Fatal(err)
	}
	started := false
	// Register cleanup immediately. Fallback handles only the registration we
	// just created; it does not resolve collisions or invoke elevated helpers.
	t.Cleanup(func() {
		command := exec.Command(exe, "uninstall")
		output, err := command.CombinedOutput()
		if err != nil {
			t.Errorf("application uninstall: %v: %s", err, output)
			own, openErr := m.OpenService(serviceName)
			if openErr == nil {
				own.Control(svc.Stop)
				if waitErr := waitServiceState(own.Query, svc.Stopped, 30*time.Second); waitErr != nil {
					t.Errorf("fallback stop: %v", waitErr)
				}
				if deleteErr := own.Delete(); deleteErr != nil {
					t.Errorf("fallback delete: %v", deleteErr)
				}
				own.Close()
			}
		}
		deadline := time.Now().Add(10 * time.Second)
		for {
			own, err := m.OpenService(serviceName)
			if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
				break
			}
			if err == nil {
				own.Close()
			}
			if time.Now().After(deadline) {
				t.Errorf("temporary registration not fully removed: %v", err)
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if _, err := os.Stat(filepath.Join(dataDir, "openilink.db")); started && err != nil {
			t.Errorf("uninstall failed to preserve database: %v", err)
		}
	})
	if err := installWindows(installConfig{ExecPath: exe, DataDir: dataDir, Listen: "127.0.0.1:0"}); err == nil {
		t.Fatal("silently replaced existing service")
	}
	sid, _, _, err := windows.LookupSID("", serviceAccount)
	if err != nil {
		t.Fatal(err)
	}
	// Test fixture owns this directory; grant only this service SID RX on its
	// copied program, without modifying the user's source executable or parents.
	sd, err := windows.GetNamedSecurityInfo(binDir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	old, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	acl, err := windows.ACLFromEntries([]windows.EXPLICIT_ACCESS{{AccessPermissions: windows.FILE_GENERIC_READ | windows.FILE_GENERIC_EXECUTE, AccessMode: windows.GRANT_ACCESS, Inheritance: windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT, Trustee: windows.TRUSTEE{TrusteeForm: windows.TRUSTEE_IS_SID, TrusteeType: windows.TRUSTEE_IS_USER, TrusteeValue: windows.TrusteeValueFromSID(sid)}}}, old)
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(binDir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION, nil, nil, acl, nil); err != nil {
		t.Fatal(err)
	}
	s, err := m.OpenService(serviceName)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	cfg, err := s.Config()
	if err != nil {
		t.Fatal(err)
	}
	args, err := windows.DecomposeCommandLine(cfg.BinaryPathName)
	if err != nil || len(args) != 11 || args[0] != expected.ExecPath || args[2] != expected.DataDir || args[6] != filepath.Join(expected.DataDir, "openilink.db") {
		t.Fatalf("SCM lost pinned Unicode paths: %#v, %v", args, err)
	}
	if !strings.EqualFold(cfg.ServiceStartName, serviceAccount) {
		t.Fatalf("wrong service identity: %s", cfg.ServiceStartName)
	}
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	if err := waitServiceState(s.Query, svc.Running, 30*time.Second); err != nil {
		t.Fatal(err)
	}
	started = true
	if _, err := s.Control(svc.Interrogate); err != nil {
		t.Fatal(err)
	}
	if err := waitServiceState(s.Query, svc.Running, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Control(svc.Stop); err != nil {
		t.Fatal(err)
	}
	if err := waitServiceState(s.Query, svc.Stopped, 30*time.Second); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(dataDir, "service.log")
	firstLog := stoppedServiceLog(t, logPath, 1)
	if !bytes.Contains(firstLog, []byte("storage connected (fs)")) {
		t.Fatal("service did not enable the console-compatible local media store")
	}
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	if err := waitServiceState(s.Query, svc.Running, 30*time.Second); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Control(svc.Stop); err != nil {
		t.Fatal(err)
	}
	if err := waitServiceState(s.Query, svc.Stopped, 30*time.Second); err != nil {
		t.Fatal(err)
	}
	logBytes := stoppedServiceLog(t, logPath, 2)
	if len(logBytes) <= len(firstLog) || !bytes.HasPrefix(logBytes, firstLog) {
		t.Fatal("restart replaced persistent startup/runtime log")
	}
	key, err := readWindowsSecret(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(logBytes, []byte(key)) || strings.Contains(cfg.BinaryPathName, key) {
		t.Fatal("saved key leaked into logs or SCM arguments")
	}
}

func stoppedServiceLog(t *testing.T, path string, stops int) []byte {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		contents, err := os.ReadFile(path)
		if err == nil && bytes.Count(contents, []byte("service stopped cleanly")) >= stops {
			return contents
		}
		if time.Now().After(deadline) {
			t.Fatalf("missing persistent shutdown output in %s (read error %v)", path, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func waitServiceState(query func() (svc.Status, error), want svc.State, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		status, err := query()
		if err != nil {
			return err
		}
		if status.State == want {
			return nil
		}
		if status.State == svc.Stopped && want == svc.Running {
			return errors.New("service stopped during startup; inspect service.log")
		}
		if time.Now().After(deadline) {
			return errors.New("service state wait timed out")
		}
		time.Sleep(100 * time.Millisecond)
	}
}
