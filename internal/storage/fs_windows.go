package storage

import (
	"path/filepath"
	"strings"
)

func validPlatformKey(key string) bool {
	for _, part := range strings.Split(key, `\`) {
		// Retain consistent device-name rejection on Windows versions that
		// differ in whether a device name with an extension is a normal file.
		base, _, _ := strings.Cut(part, ".")
		base = strings.TrimRight(base, " ")
		if base != "" && !filepath.IsLocal(base) {
			return false
		}
	}
	return true
}
