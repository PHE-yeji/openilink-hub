//go:build windows

package main

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// This opt-in test signals a real, hidden console in its own process group.
// It never sends a control event to the caller's shell or other applications.
func TestWindowsConsoleShutdown(t *testing.T) {
	exe := os.Getenv("OIH_CONSOLE_TEST_EXE")
	if exe == "" {
		t.Skip("set OIH_CONSOLE_TEST_EXE to test the compiled console application")
	}
	exe, err := filepath.Abs(exe)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	dir := filepath.Join(t.TempDir(), "前台 退出")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	log, err := os.Create(filepath.Join(dir, "console.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	cmd := exec.Command(exe, "-listen", "127.0.0.1:"+strconv.Itoa(port), "-db", filepath.Join(dir, "db", "console.db"))
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "OIH_DATA_DIR="+dir, "SECRET="+strings.Repeat("ab", 32))
	cmd.Stdout, cmd.Stderr = log, log
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.CREATE_NEW_CONSOLE,
		HideWindow:    true,
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	joined := false
	defer func() {
		if !joined {
			cmd.Process.Kill()
			<-done
		}
	}()
	client := &http.Client{Timeout: time.Second}
	ready := false
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); {
		response, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/api/info", port))
		if err == nil {
			response.Body.Close()
			if response.StatusCode == http.StatusOK {
				ready = true
				break
			}
		}
		select {
		case err := <-done:
			joined = true
			t.Fatalf("console exited before readiness: %v", err)
		default:
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !ready {
		t.Fatal("compiled console did not become ready")
	}
	kernel := windows.NewLazySystemDLL("kernel32.dll")
	free := kernel.NewProc("FreeConsole")
	free.Call() // detach only this test process, never the caller's shell
	if ok, _, err := kernel.NewProc("AttachConsole").Call(uintptr(cmd.Process.Pid)); ok == 0 {
		t.Fatalf("attach hidden child console: %v", err)
	}
	defer free.Call()
	// CTRL_BREAK_EVENT is delivered only to the child's new process group and
	// is reported as os.Interrupt by Go's Windows signal support.
	if ok, _, err := kernel.NewProc("GenerateConsoleCtrlEvent").Call(1, uintptr(cmd.Process.Pid)); ok == 0 {
		t.Fatalf("send control event to child group: %v", err)
	}
	select {
	case err := <-done:
		joined = true
		if err != nil {
			t.Fatalf("console did not exit cleanly on control event: %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("console did not stop after control event")
	}
}
