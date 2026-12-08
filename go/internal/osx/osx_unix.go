//go:build unix

package osx

import (
	"os"
	"os/user"
	"strconv"
	"syscall"
)

// Writable reports whether the current user may write path.
func Writable(path string) bool { return syscall.Access(path, 2) == nil }

// ReadWritable reports whether the current user may read and write path.
func ReadWritable(path string) bool { return syscall.Access(path, 6) == nil }

// Owned reports whether the current user owns path.
func Owned(path string) bool {
	fi, err := os.Stat(path)
	if err != nil {
		return false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Getuid()
}

func ownerGroup(fi os.FileInfo) (string, string) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return "?", "?"
	}
	owner, group := strconv.Itoa(int(st.Uid)), strconv.Itoa(int(st.Gid))
	if u, err := user.LookupId(owner); err == nil {
		owner = u.Username
	}
	if g, err := user.LookupGroupId(group); err == nil {
		group = g.Name
	}
	return owner, group
}
