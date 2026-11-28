//go:build windows

package daemon

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

func readWindowsSecret(dataDir string) (string, error) {
	path := filepath.Join(dataDir, "config.env")
	info, err := os.Lstat(path)
	if err != nil {
		return "", fmt.Errorf("read saved service key %s: %w", path, err)
	}
	if !info.Mode().IsRegular() || info.Size() != 72 {
		return "", errors.New("config.env must contain exactly SECRET=<64 lowercase hexadecimal characters> followed by LF")
	}
	contents, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read saved service key: %w", err)
	}
	if len(contents) != 72 || string(contents[:7]) != "SECRET=" || contents[71] != '\n' {
		return "", errors.New("malformed config.env; expected SECRET=<64 lowercase hexadecimal characters> followed by LF")
	}
	key := string(contents[7:71])
	if _, err := hex.DecodeString(key); err != nil || strings.ToLower(key) != key {
		return "", errors.New("malformed config.env; saved key must be 64 lowercase hexadecimal characters")
	}
	return key, nil
}

// LoadWindowsSecret pins the service's encryption key to the same protected
// file used by the launcher. Missing/malformed files never fall back to a key
// from the SCM account's environment, and key bytes never enter error messages.
func LoadWindowsSecret(dataDir string) error {
	key, err := readWindowsSecret(dataDir)
	if err != nil {
		return err
	}
	return os.Setenv("SECRET", key)
}

// LoadConsoleSecret shares the launcher's saved key while retaining legacy raw
// console behavior when no saved file exists. An explicit environment key wins;
// a later -secret flag parsed by config.Parse takes precedence over both.
func LoadConsoleSecret(dataDir string) error {
	if os.Getenv("SECRET") != "" {
		return nil
	}
	if _, err := os.Lstat(filepath.Join(dataDir, "config.env")); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	return LoadWindowsSecret(dataDir)
}

func keyForNewWindowsSecret(dataDir string) (string, error) {
	key := os.Getenv("SECRET")
	if key != "" {
		if len(key) != 64 || strings.ToLower(key) != key {
			return "", errors.New("SECRET must be the original 64-character lowercase hexadecimal key; restore or migrate the known legacy key to config.env before installing")
		}
		if _, err := hex.DecodeString(key); err != nil {
			return "", errors.New("SECRET must be the original 64-character lowercase hexadecimal key")
		}
		return key, nil
	}
	if _, err := os.Stat(filepath.Join(dataDir, "openilink.db")); err == nil {
		return "", errors.New("existing database without config.env: refusing to generate a replacement encryption key; supply the original 64-hex SECRET or restore/migrate the known legacy key first")
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	keyBytes := make([]byte, 32)
	if _, err := rand.Read(keyBytes); err != nil {
		return "", err
	}
	return hex.EncodeToString(keyBytes), nil
}

func ensureWindowsSecret(dataDir string, serviceSID *windows.SID) error {
	path := filepath.Join(dataDir, "config.env")
	var newKey string
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		var err error
		newKey, err = keyForNewWindowsSecret(dataDir)
		if err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	token, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	// Protected ACL: installer owner, SYSTEM, Administrators have full access;
	// this exact virtual account can only read. Directory Modify cannot inherit.
	sddl := "D:P(A;;FA;;;" + token.User.Sid.String() + ")(A;;FA;;;SY)(A;;FA;;;BA)(A;;FR;;;" + serviceSID.String() + ")"
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return err
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	attributes := &windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd}
	handle, err := windows.CreateFile(name, windows.GENERIC_WRITE, 0, attributes, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if errors.Is(err, windows.ERROR_FILE_EXISTS) || errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		if _, err := readWindowsSecret(dataDir); err != nil {
			return err
		}
	} else if err != nil {
		return fmt.Errorf("create protected config.env: %w", err)
	} else {
		file := os.NewFile(uintptr(handle), path)
		if newKey == "" {
			file.Close()
			os.Remove(path)
			return errors.New("config.env disappeared while installing; retry with the original key")
		}
		_, writeErr := file.WriteString("SECRET=" + newKey + "\n")
		err := errors.Join(writeErr, file.Sync(), file.Close())
		if err != nil {
			return fmt.Errorf("write protected config.env: %w", err)
		}
	}
	acl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil)
}
