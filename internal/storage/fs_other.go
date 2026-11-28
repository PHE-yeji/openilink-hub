//go:build !windows

package storage

func validPlatformKey(string) bool { return true }
