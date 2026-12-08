//go:build windows

package osx

import (
	"os"
	"path/filepath"
)

// Writable reports whether a file can be created in the directory path.
func Writable(path string) bool {
	f, err := os.CreateTemp(path, ".crew-w")
	if err != nil {
		return false
	}
	f.Close()
	os.Remove(f.Name())
	return true
}

// ReadWritable is Writable on Windows.
func ReadWritable(path string) bool { return Writable(filepath.Dir(path)) }

// Owned is always true on Windows.
func Owned(string) bool { return true }

func ownerGroup(os.FileInfo) (string, string) { return "?", "?" }
