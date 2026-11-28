//go:build !windows

package daemon

import (
	"context"
	"fmt"
	"runtime"
)

func installWindows(installConfig) error {
	return fmt.Errorf("Windows SCM unavailable on %s", runtime.GOOS)
}
func uninstallWindows() error { return fmt.Errorf("Windows SCM unavailable on %s", runtime.GOOS) }

// RunService is only used by the Windows SCM command.
func RunService(dataDir string, run func(context.Context) error) error {
	return fmt.Errorf("Windows SCM unavailable on %s", runtime.GOOS)
}

func LoadConsoleSecret(dataDir string) error { return nil }
