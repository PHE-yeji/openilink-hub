//go:build windows

package daemon

import (
	"context"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

const serviceName = "openilink-hub"
const serviceDescription = "OpeniLink Hub native Windows service"
const serviceAccount = `NT SERVICE\openilink-hub`

func windowsServiceConfig(cfg installConfig) (mgr.Config, []string, error) {
	var err error
	cfg, err = canonicalWindowsInstallConfig(cfg)
	if err != nil {
		return mgr.Config{}, nil, err
	}
	_, port, _ := net.SplitHostPort(cfg.Listen)
	origin := os.Getenv("RP_ORIGIN")
	if origin == "" {
		origin = "http://localhost:" + port
	}
	parsed, err := url.Parse(origin)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Hostname() == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || (parsed.Path != "" && parsed.Path != "/") {
		return mgr.Config{}, nil, errors.New("RP_ORIGIN must be an absolute HTTP(S) origin")
	}
	rpid := os.Getenv("RP_ID")
	if rpid == "" {
		rpid = parsed.Hostname()
	}
	return mgr.Config{
		DisplayName: "OpeniLink Hub", Description: serviceDescription,
		StartType: mgr.StartManual, ErrorControl: mgr.ErrorNormal,
		ServiceStartName: serviceAccount, SidType: windows.SERVICE_SID_TYPE_UNRESTRICTED,
	}, []string{"service", cfg.DataDir, "-listen", cfg.Listen, "-db", filepath.Join(cfg.DataDir, "openilink.db"), "-origin", origin, "-rpid", rpid}, nil
}

// connectSCM requests only rights needed by this operation. In particular,
// uninstall does not require the right to create additional services.
func connectSCM(access uint32) (*mgr.Mgr, error) {
	h, err := windows.OpenSCManager(nil, nil, access)
	if err != nil {
		return nil, privilegeError("open Windows Service Control Manager", err)
	}
	return &mgr.Mgr{Handle: h}, nil
}

func privilegeError(operation string, err error) error {
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return fmt.Errorf("%s: %w; use a terminal with service-management rights (no automatic elevation is attempted)", operation, err)
	}
	return fmt.Errorf("%s: %w", operation, err)
}

func installWindows(cfg installConfig) (result error) {
	cfg, err := canonicalWindowsInstallConfig(cfg)
	if err != nil {
		return err
	}
	m, err := connectSCM(windows.SC_MANAGER_CONNECT | windows.SC_MANAGER_CREATE_SERVICE)
	if err != nil {
		return err
	}
	defer m.Disconnect()
	// Inspect before touching paths. CreateService also atomically rejects a
	// service created between this check and registration; no update is used.
	existing, err := m.OpenService(serviceName)
	if err == nil {
		existing.Close()
		return fmt.Errorf("service %q already exists; inspect it and explicitly uninstall before installing", serviceName)
	}
	if !errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return privilegeError("inspect existing service", err)
	}
	if err := os.MkdirAll(cfg.DataDir, 0700); err != nil {
		return fmt.Errorf("create service data directory: %w", err)
	}
	// Re-resolve after creation, before registration or any inheritable grant.
	cfg, err = canonicalWindowsInstallConfig(cfg)
	if err != nil {
		return err
	}
	paths, err := pinServicePaths(cfg)
	if err != nil {
		return err
	}
	defer paths.Close()
	c, args, err := windowsServiceConfig(cfg)
	if err != nil {
		return err
	}
	s, err := m.CreateService(serviceName, cfg.ExecPath, c, args...)
	if err != nil {
		return privilegeError("create service (existing services are never replaced)", err)
	}
	defer s.Close()
	defer func() {
		if result != nil {
			result = errors.Join(result, s.Delete())
		}
	}()
	if err := grantServiceDataAccess(paths.data); err != nil {
		return fmt.Errorf("grant service data access (registration rolled back): %w", err)
	}
	sid, _, _, err := windows.LookupSID("", serviceAccount)
	if err != nil {
		return err
	}
	if err := ensureWindowsSecret(cfg.DataDir, sid); err != nil {
		return fmt.Errorf("prepare saved service key (registration rolled back): %w", err)
	}
	fmt.Printf("Service installed (manual start): %s\nAccount: %s\nData: %s\nDatabase: %s\nLog: %s\n", serviceName, serviceAccount, cfg.DataDir, filepath.Join(cfg.DataDir, "openilink.db"), filepath.Join(cfg.DataDir, "service.log"))
	fmt.Println("Start with PowerShell: Start-Service openilink-hub")
	fmt.Println("The service account needs read/execute access to the executable and its parent path. Only the data directory receives service Modify access; existing ACLs are retained.")
	return nil
}

// Grant Modify (not ownership or ACL-changing rights) to this service's unique
// SID. Do not grant Users/Everyone/LocalService access or recurse over profiles.
// Existing ACL entries and inherited permissions are deliberately preserved.
func grantServiceDataAccess(data windows.Handle) error {
	sid, _, _, err := windows.LookupSID("", serviceAccount)
	if err != nil {
		return err
	}
	sd, err := windows.GetSecurityInfo(data, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	old, _, err := sd.DACL()
	if err != nil {
		return err
	}
	acl, err := windows.ACLFromEntries([]windows.EXPLICIT_ACCESS{{
		AccessPermissions: windows.FILE_GENERIC_READ | windows.FILE_GENERIC_WRITE | windows.FILE_GENERIC_EXECUTE | windows.DELETE,
		AccessMode:        windows.GRANT_ACCESS, Inheritance: windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT,
		Trustee: windows.TRUSTEE{TrusteeForm: windows.TRUSTEE_IS_SID, TrusteeType: windows.TRUSTEE_IS_USER, TrusteeValue: windows.TrusteeValueFromSID(sid)},
	}}, old)
	if err != nil {
		return err
	}
	return windows.SetSecurityInfo(data, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION, nil, nil, acl, nil)
}

func uninstallWindows() error {
	m, err := connectSCM(windows.SC_MANAGER_CONNECT)
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(serviceName)
	if err != nil {
		return privilegeError("open service for uninstall", err)
	}
	defer s.Close()
	c, err := s.Config()
	if err != nil {
		return err
	}
	args, err := windows.DecomposeCommandLine(c.BinaryPathName)
	exe, exeErr := os.Executable()
	if exeErr != nil {
		return exeErr
	}
	exe, exeErr = resolveServicePath(exe, false)
	if exeErr != nil {
		return exeErr
	}
	if err != nil || (len(args) != 7 && len(args) != 11) || !strings.EqualFold(args[0], exe) || args[1] != "service" || !filepath.IsAbs(args[2]) || c.Description != serviceDescription || !strings.EqualFold(c.ServiceStartName, serviceAccount) {
		return errors.New("refusing to remove an unrecognized service or one installed from another executable path; inspect it in Services")
	}
	deadline := time.Now().Add(45 * time.Second)
	for {
		status, err := s.Query()
		if err != nil {
			return err
		}
		if status.State == svc.Stopped {
			break
		}
		if time.Now().After(deadline) {
			return errors.New("service has not stopped after 45 seconds; registration and data retained")
		}
		if status.State != svc.StopPending {
			if _, err := s.Control(svc.Stop); err != nil && !errors.Is(err, windows.ERROR_SERVICE_CANNOT_ACCEPT_CTRL) && !errors.Is(err, windows.ERROR_SERVICE_NOT_ACTIVE) {
				return fmt.Errorf("stop service: %w", err)
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	if err := s.Delete(); err != nil {
		return fmt.Errorf("delete stopped service: %w", err)
	}
	fmt.Println("Service removed. Database, configuration, logs, and data ACLs retained.")
	return nil
}

type serviceHandler struct {
	run func(context.Context) error
	err error // read only after Execute / svc.Run has returned
}

func (h *serviceHandler) Execute(_ []string, requests <-chan svc.ChangeRequest, statuses chan<- svc.Status) (bool, uint32) {
	r := &readiness{ready: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.WithValue(context.Background(), readinessKey{}, r))
	defer cancel()
	status := svc.Status{State: svc.StartPending, CheckPoint: 1, WaitHint: 10000}
	statuses <- status
	done := make(chan error, 1)
	go func() {
		var err error
		defer func() {
			if p := recover(); p != nil {
				err = fmt.Errorf("service panic: %v\n%s", p, debug.Stack())
			}
			done <- err
		}()
		err = h.run(ctx)
	}()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	ready := r.ready
	stopping := false
	for {
		select {
		case <-ready:
			ready = nil
			if !stopping {
				status = svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
				statuses <- status
			}
		case request, ok := <-requests:
			if !ok {
				requests = nil
				request.Cmd = svc.Stop
			}
			switch request.Cmd {
			case svc.Interrogate:
				statuses <- status
			case svc.Stop, svc.Shutdown:
				if !stopping {
					stopping = true
					status = svc.Status{State: svc.StopPending, CheckPoint: 1, WaitHint: 10000}
					statuses <- status
					cancel()
				}
			}
		case <-ticker.C:
			if status.State == svc.StartPending || status.State == svc.StopPending {
				status.CheckPoint++
				statuses <- status
			}
		case err := <-done:
			if err == nil && !stopping {
				err = errors.New("service runtime returned unexpectedly")
			}
			h.err = err
			if err != nil {
				slog.Error("service failed", "err", err)
				return true, 1
			}
			return false, 0
		}
	}
}

// RunService binds the install-time data path before the application parses
// configuration. SCM's working directory and account profile are never defaults.
func RunService(dataDir string, run func(context.Context) error) (result error) {
	isService, err := svc.IsWindowsService()
	if err != nil {
		return fmt.Errorf("detect Windows service: %w", err)
	}
	if !isService {
		return errors.New("the service command must be launched by Windows SCM; run without 'service' for console mode")
	}
	if !filepath.IsAbs(dataDir) {
		return errors.New("service data directory must be absolute")
	}
	logFile, err := os.OpenFile(filepath.Join(dataDir, "service.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return fmt.Errorf("open persistent service log: %w", err)
	}
	defer func() { result = errors.Join(result, logFile.Sync(), logFile.Close()) }()
	os.Stdout, os.Stderr = logFile, logFile
	log.SetOutput(logFile)
	slog.SetDefault(slog.New(slog.NewTextHandler(logFile, nil)))
	if err := debug.SetCrashOutput(logFile, debug.CrashOptions{}); err != nil {
		return fmt.Errorf("set service crash output: %w", err)
	}
	defer debug.SetCrashOutput(nil, debug.CrashOptions{})
	if err := prepareWindowsServiceEnvironment(dataDir); err != nil {
		slog.Error("service configuration failed", "err", err)
		return err
	}
	if err := os.Chdir(dataDir); err != nil {
		return fmt.Errorf("set service working directory: %w", err)
	}
	slog.Info("service starting", "data", dataDir)
	h := &serviceHandler{run: run}
	err = svc.Run(serviceName, h)
	result = errors.Join(err, h.err)
	if result != nil {
		slog.Error("service stopped with error", "err", result)
	} else {
		slog.Info("service stopped cleanly")
	}
	return result
}

func prepareWindowsServiceEnvironment(dataDir string) error {
	if err := os.Setenv("OIH_DATA_DIR", dataDir); err != nil {
		return err
	}
	// Match the console launcher's local media default. An explicitly configured
	// storage path or S3 endpoint retains the normal application's precedence.
	if os.Getenv("STORAGE_PATH") == "" {
		if err := os.Setenv("STORAGE_PATH", filepath.Join(dataDir, "media")); err != nil {
			return err
		}
	}
	return LoadWindowsSecret(dataDir)
}
