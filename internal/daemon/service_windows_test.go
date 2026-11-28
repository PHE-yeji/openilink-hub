//go:build windows

package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

func TestWindowsServicePreparesLocalMedia(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.env"), []byte("SECRET="+strings.Repeat("ab", 32)+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OIH_DATA_DIR", "")
	t.Setenv("STORAGE_PATH", "")
	t.Setenv("SECRET", "")
	if err := prepareWindowsServiceEnvironment(dir); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv("STORAGE_PATH"); got != filepath.Join(dir, "media") {
		t.Fatalf("service media path=%q; console media would be inaccessible", got)
	}
	t.Setenv("STORAGE_PATH", filepath.Join(dir, "custom media"))
	if err := prepareWindowsServiceEnvironment(dir); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv("STORAGE_PATH"); got != filepath.Join(dir, "custom media") {
		t.Fatal("overwrote explicit service media path")
	}
}

func TestWindowsServiceArguments(t *testing.T) {
	t.Setenv("RP_ORIGIN", "")
	t.Setenv("RP_ID", "")
	root := t.TempDir()
	execDir := filepath.Join(root, "应用 程序")
	if err := os.MkdirAll(execDir, 0700); err != nil {
		t.Fatal(err)
	}
	cfg := installConfig{ExecPath: filepath.Join(execDir, "oih.exe"), DataDir: filepath.Join(root, "应用 数据", "Hub"), Listen: "127.0.0.1:9800"}
	if err := os.WriteFile(cfg.ExecPath, []byte("inert executable fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	// Windows may expose TEMP through an 8.3 alias (e.g. RUNNER~1). The
	// installed command intentionally uses the real target, not that spelling.
	var err error
	cfg, err = canonicalWindowsInstallConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	c, args, err := windowsServiceConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"service", cfg.DataDir, "-listen", "127.0.0.1:9800", "-db", filepath.Join(cfg.DataDir, "openilink.db"), "-origin", "http://localhost:9800", "-rpid", "localhost"}
	if !reflect.DeepEqual(args, want) {
		t.Fatalf("args = %#v", args)
	}
	// Match mgr.CreateService's actual quoting, then ask Windows to parse it.
	command := syscall.EscapeArg(cfg.ExecPath)
	for _, arg := range args {
		command += " " + syscall.EscapeArg(arg)
	}
	got, err := windows.DecomposeCommandLine(command)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, append([]string{cfg.ExecPath}, want...)) {
		t.Fatalf("parsed = %#v", got)
	}
	if c.ServiceStartName != `NT SERVICE\openilink-hub` || c.StartType != mgr.StartManual || c.SidType != windows.SERVICE_SID_TYPE_UNRESTRICTED {
		t.Fatalf("unsafe service identity/config: %+v", c)
	}
	for _, bad := range []installConfig{
		{ExecPath: cfg.ExecPath, DataDir: `relative`, Listen: cfg.Listen},
		{ExecPath: cfg.ExecPath, DataDir: execDir, Listen: cfg.Listen},
		{ExecPath: cfg.ExecPath, DataDir: cfg.DataDir, Listen: "invalid"},
	} {
		if _, _, err := windowsServiceConfig(bad); err == nil {
			t.Fatalf("accepted unsafe config %+v", bad)
		}
	}
	cfg.Listen = "127.0.0.1:9900"
	_, customArgs, err := windowsServiceConfig(cfg)
	if err != nil || customArgs[7] != "http://localhost:9900" || customArgs[9] != "localhost" {
		t.Fatalf("custom service port: %v, %v", customArgs, err)
	}
	t.Setenv("RP_ORIGIN", "https://hub.example")
	t.Setenv("RP_ID", "hub.example")
	_, customArgs, err = windowsServiceConfig(cfg)
	if err != nil || customArgs[7] != "https://hub.example" || customArgs[9] != "hub.example" {
		t.Fatalf("explicit service origin: %v, %v", customArgs, err)
	}
}

type handlerResult struct {
	specific bool
	code     uint32
}

func startHandler(t *testing.T, run func(context.Context) error) (*serviceHandler, chan svc.ChangeRequest, chan svc.Status, chan handlerResult) {
	t.Helper()
	h := &serviceHandler{run: run}
	controls := make(chan svc.ChangeRequest, 8)
	statuses := make(chan svc.Status, 64)
	done := make(chan handlerResult, 1)
	go func() { specific, code := h.Execute(nil, controls, statuses); done <- handlerResult{specific, code} }()
	return h, controls, statuses, done
}

func nextStatus(t *testing.T, statuses <-chan svc.Status, want svc.State) svc.Status {
	t.Helper()
	select {
	case got := <-statuses:
		if got.State != want {
			t.Fatalf("state = %v, want %v", got.State, want)
		}
		return got
	case <-time.After(3 * time.Second):
		t.Fatal("handler status timed out")
	}
	return svc.Status{}
}

func TestServiceHandlerStopWaitsForCleanup(t *testing.T) {
	for _, command := range []svc.Cmd{svc.Stop, svc.Shutdown} {
		t.Run(commandName(command), func(t *testing.T) {
			release := make(chan struct{})
			defer close(release)
			canceled := make(chan struct{})
			h, controls, statuses, done := startHandler(t, func(ctx context.Context) error {
				NotifyReady(ctx)
				<-ctx.Done()
				close(canceled)
				<-release
				return nil
			})
			nextStatus(t, statuses, svc.StartPending)
			running := nextStatus(t, statuses, svc.Running)
			if running.Accepts != svc.AcceptStop|svc.AcceptShutdown {
				t.Fatalf("accepts = %v", running.Accepts)
			}
			controls <- svc.ChangeRequest{Cmd: svc.Interrogate}
			if got := nextStatus(t, statuses, svc.Running); got != running {
				t.Fatalf("interrogate changed status: %+v", got)
			}
			controls <- svc.ChangeRequest{Cmd: command}
			pending := nextStatus(t, statuses, svc.StopPending)
			if pending.WaitHint == 0 {
				t.Fatal("no stop wait hint")
			}
			select {
			case <-canceled:
			case <-time.After(3 * time.Second):
				t.Fatal("context not canceled")
			}
			select {
			case <-done:
				t.Fatal("reported stopped before cleanup completed")
			default:
			}
			controls <- svc.ChangeRequest{Cmd: svc.Interrogate}
			nextStatus(t, statuses, svc.StopPending)
			release <- struct{}{}
			select {
			case result := <-done:
				if result.code != 0 || h.err != nil {
					t.Fatalf("result = %+v, err = %v", result, h.err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("stop timed out")
			}
		})
	}
}

func commandName(command svc.Cmd) string {
	if command == svc.Stop {
		return "stop"
	}
	return "shutdown"
}

func TestServiceHandlerFailures(t *testing.T) {
	failure := errors.New("database startup failure")
	for _, tc := range []struct {
		name string
		run  func(context.Context) error
		want string
	}{
		{"startup", func(context.Context) error { return failure }, failure.Error()},
		{"runtime", func(ctx context.Context) error { NotifyReady(ctx); return failure }, failure.Error()},
		{"unexpected return", func(context.Context) error { return nil }, "unexpectedly"},
		{"panic", func(context.Context) error { panic("broken startup") }, "broken startup"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, _, statuses, done := startHandler(t, tc.run)
			nextStatus(t, statuses, svc.StartPending)
			select {
			case result := <-done:
				if !result.specific || result.code == 0 || h.err == nil || !strings.Contains(h.err.Error(), tc.want) {
					t.Fatalf("result = %+v, err = %v", result, h.err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("failure not reported")
			}
		})
	}
}

func TestServiceHandlerStopDuringStartup(t *testing.T) {
	h, controls, statuses, done := startHandler(t, func(ctx context.Context) error { <-ctx.Done(); return nil })
	nextStatus(t, statuses, svc.StartPending)
	controls <- svc.ChangeRequest{Cmd: svc.Stop}
	nextStatus(t, statuses, svc.StopPending)
	select {
	case result := <-done:
		if result.code != 0 || h.err != nil {
			t.Fatalf("result %+v, err %v", result, h.err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("startup cancellation stuck")
	}
}

func TestLoadWindowsSecret(t *testing.T) {
	key := strings.Repeat("a1", 32)
	for _, tc := range []struct {
		name, contents string
		valid          bool
	}{
		{"valid", "SECRET=" + key + "\n", true},
		{"short", "SECRET=short\n", false},
		{"uppercase", "SECRET=" + strings.Repeat("AB", 32) + "\n", false},
		{"extra variable", "SECRET=" + key + "\nOTHER=value\n", false},
		{"missing newline", "SECRET=" + key, false},
		{"BOM", "\ufeffSECRET=" + key + "\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("SECRET", "machine-secret-must-not-win")
			if err := os.WriteFile(filepath.Join(dir, "config.env"), []byte(tc.contents), 0600); err != nil {
				t.Fatal(err)
			}
			err := LoadWindowsSecret(dir)
			if tc.valid {
				if err != nil {
					t.Fatal(err)
				}
				if os.Getenv("SECRET") != key {
					t.Fatal("pinned key not used")
				}
			} else if err == nil {
				t.Fatal("accepted malformed saved key")
			} else {
				if strings.Contains(err.Error(), tc.contents) {
					t.Fatal("key content leaked through error")
				}
				if os.Getenv("SECRET") != "machine-secret-must-not-win" {
					t.Fatal("malformed input changed process secret")
				}
			}
		})
	}
	t.Run("missing is an error", func(t *testing.T) {
		if err := LoadWindowsSecret(t.TempDir()); err == nil {
			t.Fatal("silently accepted missing key")
		}
	})
}

func TestEnsureWindowsSecretPreservesKeyAndProtectsACL(t *testing.T) {
	t.Setenv("SECRET", "")
	dir := t.TempDir()
	// A known SID makes this test independent of SCM registration/privilege.
	sid, err := windows.CreateWellKnownSid(windows.WinLocalServiceSid)
	if err != nil {
		t.Fatal(err)
	}
	if err := ensureWindowsSecret(dir, sid); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config.env")
	first, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("SECRET", "")
	if err := LoadWindowsSecret(dir); err != nil {
		t.Fatal(err)
	}
	if len(os.Getenv("SECRET")) != 64 {
		t.Fatal("wrong generated key size")
	}
	if err := ensureWindowsSecret(dir, sid); err != nil {
		t.Fatal(err)
	}
	again, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(first) != string(again) {
		t.Fatal("reinstallation rotated existing key")
	}
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	control, _, err := sd.Control()
	if err != nil {
		t.Fatal(err)
	}
	if control&windows.SE_DACL_PROTECTED == 0 {
		t.Fatal("secret ACL inherits service Modify access")
	}
	sddl := sd.String()
	if strings.Contains(sddl, ";;;WD)") || strings.Contains(sddl, ";;;BU)") {
		t.Fatalf("broad ACL grant: %s", sddl)
	}
	if !strings.Contains(sddl, ";;;LS)") {
		t.Fatalf("service SID cannot read config: %s", sddl)
	}
	if err := os.WriteFile(path, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := ensureWindowsSecret(dir, sid); err == nil {
		t.Fatal("overwrote malformed existing config")
	}
}

func TestLoadConsoleSecret(t *testing.T) {
	key := strings.Repeat("ab", 32)
	for _, tc := range []struct {
		name, env, saved, want string
		absent, wantError      bool
	}{
		{name: "shared launcher key", saved: "SECRET=" + key + "\n", want: key},
		{name: "explicit environment wins", env: "explicit-environment-key", saved: "SECRET=" + key + "\n", want: "explicit-environment-key"},
		{name: "missing retains legacy behavior", absent: true},
		{name: "malformed fails", saved: "SECRET=broken\n", wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("SECRET", tc.env)
			path := filepath.Join(dir, "config.env")
			if !tc.absent {
				if err := os.WriteFile(path, []byte(tc.saved), 0600); err != nil {
					t.Fatal(err)
				}
			}
			err := LoadConsoleSecret(dir)
			if (err != nil) != tc.wantError {
				t.Fatalf("error=%v, wantError=%v", err, tc.wantError)
			}
			if os.Getenv("SECRET") != tc.want {
				t.Fatal("console did not preserve saved/environment key precedence")
			}
			if tc.absent {
				if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("console generated a key file")
				}
			} else {
				contents, err := os.ReadFile(path)
				if err != nil || string(contents) != tc.saved {
					t.Fatal("console rewrote saved key")
				}
			}
		})
	}
}

func TestEnsureWindowsSecretNeverRekeysExistingDatabase(t *testing.T) {
	sid, err := windows.CreateWellKnownSid(windows.WinLocalServiceSid)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, env string
		allowed   bool
	}{
		{"missing legacy key", "", false},
		{"invalid legacy key", "change-me-in-production", false},
		{"known legacy key", strings.Repeat("ab", 32), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			db := filepath.Join(dir, "openilink.db")
			original := "existing encrypted database fixture"
			if err := os.WriteFile(db, []byte(original), 0600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("SECRET", tc.env)
			err := ensureWindowsSecret(dir, sid)
			if tc.allowed {
				if err != nil {
					t.Fatal(err)
				}
				key, err := readWindowsSecret(dir)
				if err != nil || key != tc.env {
					t.Fatal("known original key was not preserved")
				}
			} else {
				if err == nil {
					t.Fatal("silently generated a replacement key for existing database")
				}
				if _, err := os.Stat(filepath.Join(dir, "config.env")); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("wrote config.env on refusal: %v", err)
				}
			}
			contents, err := os.ReadFile(db)
			if err != nil || string(contents) != original {
				t.Fatal("modified existing database")
			}
		})
	}
}
