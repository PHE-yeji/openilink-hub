//go:build windows

package storage

import (
	"bytes"
	"context"
	"path/filepath"
	"testing"
)

func TestFSStoreWindowsSpecialPaths(t *testing.T) {
	fs, err := NewFS(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{
		`/etc/passwd`, `\rooted`, `C:relative`, `C:\absolute`,
		`\\server\share\file`, `\\?\C:\file`, `\\.\NUL`,
		`file.txt:stream`, `nested/file.txt:stream`,
		`NUL`, `CON`, `con.txt`, `aux.jpg`, `PRN`, `COM1`, `LPT9.txt`,
		`nested/NUL.txt`, `nested/COM1`, `..\escape`,
	} {
		t.Run(key, func(t *testing.T) {
			if path, err := fs.safePath(key); err == nil {
				t.Fatalf("unsafe Windows key %q resolved to %q", key, path)
			}
		})
	}
}

func TestFSStoreWindowsUnicodeDirectory(t *testing.T) {
	fs, err := NewFS(filepath.Join(t.TempDir(), "中文 媒体"), "/media")
	if err != nil {
		t.Fatal(err)
	}
	key := "机器人/语音 文件.wav"
	want := []byte{0, 1, 255, 13, 10, 0, 128}
	if _, err := fs.Put(context.Background(), key, "audio/wav", want); err != nil {
		t.Fatal(err)
	}
	got, err := fs.Get(context.Background(), key)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("binary media = %v, error = %v; want %v", got, err, want)
	}
}
