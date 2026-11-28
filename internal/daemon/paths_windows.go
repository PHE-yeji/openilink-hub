//go:build windows

package daemon

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

func finalServicePath(handle windows.Handle) (string, error) {
	buffer := make([]uint16, 512)
	for {
		n, err := windows.GetFinalPathNameByHandle(handle, &buffer[0], uint32(len(buffer)), 0)
		if err != nil {
			return "", err
		}
		if n >= uint32(len(buffer)) {
			buffer = make([]uint16, n+1)
			continue
		}
		path := windows.UTF16ToString(buffer[:n])
		if strings.HasPrefix(path, `\\?\UNC\`) {
			path = `\\` + path[len(`\\?\UNC\`):]
		} else {
			path = strings.TrimPrefix(path, `\\?\`)
		}
		return filepath.Clean(path), nil
	}
}

// Resolve existing objects through Windows handles: EvalSymlinks alone does
// not reliably collapse intermediate junctions. For a new data path, resolve
// its nearest existing parent and append only the missing components.
func resolveServicePath(path string, allowMissing bool) (string, error) {
	current := filepath.Clean(path)
	var missing []string
	for {
		name, err := windows.UTF16PtrFromString(current)
		if err != nil {
			return "", err
		}
		handle, err := windows.CreateFile(name, windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
		if err == nil {
			resolved, resolveErr := finalServicePath(handle)
			windows.CloseHandle(handle)
			if resolveErr != nil {
				return "", resolveErr
			}
			for i := len(missing) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, missing[i])
			}
			return resolved, nil
		}
		if !allowMissing || !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(current)
		if parent == current {
			return "", err
		}
		missing = append(missing, filepath.Base(current))
		current = parent
	}
}

func canonicalWindowsInstallConfig(cfg installConfig) (installConfig, error) {
	if !filepath.IsAbs(cfg.ExecPath) || !filepath.IsAbs(cfg.DataDir) || strings.ContainsAny(cfg.ExecPath+cfg.DataDir, "\x00\r\n\"") {
		return cfg, errors.New("service executable and data directory must be absolute paths without quotes or control characters")
	}
	if !listenRe.MatchString(cfg.Listen) {
		return cfg, fmt.Errorf("invalid service listen address: %q", cfg.Listen)
	}
	var err error
	cfg.ExecPath, err = resolveServicePath(cfg.ExecPath, false)
	if err != nil {
		return cfg, fmt.Errorf("resolve real service executable: %w", err)
	}
	cfg.DataDir, err = resolveServicePath(cfg.DataDir, true)
	if err != nil {
		return cfg, fmt.Errorf("resolve real service data directory: %w", err)
	}
	rel, err := filepath.Rel(strings.ToLower(cfg.DataDir), strings.ToLower(cfg.ExecPath))
	if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return cfg, errors.New("service executable must be outside the service-writable data directory")
	}
	return cfg, nil
}

type servicePathHandles struct {
	handles []windows.Handle
	data    windows.Handle
}

func (paths *servicePathHandles) Close() {
	for i := len(paths.handles) - 1; i >= 0; i-- {
		windows.CloseHandle(paths.handles[i])
	}
}

// Hold each canonical parent against rename/reparse substitution until service
// registration and ACL setup finish. The ACL is applied through the validated
// directory handle, never by traversing the caller's path spelling again.
func pinServicePaths(cfg installConfig) (_ *servicePathHandles, result error) {
	paths := &servicePathHandles{}
	defer func() {
		if result != nil {
			paths.Close()
		}
	}()
	seen := map[string]windows.Handle{}
	for _, target := range []string{cfg.ExecPath, cfg.DataDir} {
		var ancestors []string
		for path := target; ; path = filepath.Dir(path) {
			ancestors = append(ancestors, path)
			if filepath.Dir(path) == path {
				break
			}
		}
		for i := len(ancestors) - 1; i >= 0; i-- {
			path := ancestors[i]
			key := strings.ToLower(path)
			if _, ok := seen[key]; ok {
				continue
			}
			name, err := windows.UTF16PtrFromString(path)
			if err != nil {
				return nil, err
			}
			// Attribute-only opens do not enforce Windows sharing exclusions.
			// Read/list access is required to prevent rename/reparse replacement.
			access := uint32(windows.GENERIC_READ)
			if strings.EqualFold(path, cfg.DataDir) {
				access |= windows.READ_CONTROL | windows.WRITE_DAC
			}
			handle, err := windows.CreateFile(name, access, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
			if err != nil {
				return nil, fmt.Errorf("pin service path %s: %w", path, err)
			}
			paths.handles = append(paths.handles, handle)
			resolved, err := finalServicePath(handle)
			if err != nil {
				return nil, err
			}
			if !strings.EqualFold(resolved, filepath.Clean(path)) {
				return nil, fmt.Errorf("service path changed during installation: %s", path)
			}
			seen[key] = handle
		}
	}
	paths.data = seen[strings.ToLower(cfg.DataDir)]
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(paths.data, &info); err != nil {
		return nil, err
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 {
		return nil, errors.New("service data path is not a directory")
	}
	return paths, nil
}
