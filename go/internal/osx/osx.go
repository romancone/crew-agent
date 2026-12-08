// Package osx holds the few host checks that differ by platform.
package osx

import (
	"fmt"
	"os"
	"os/user"
	"regexp"
	"runtime"
	"strconv"
	"strings"

	"crew-agent/internal/shell"
)

// Username is the current user's login name.
func Username() string {
	if u, err := user.Current(); err == nil {
		return u.Username
	}
	return os.Getenv("USER")
}

// Groupname is the current user's primary group name.
func Groupname() string {
	if u, err := user.Current(); err == nil {
		if g, err := user.LookupGroupId(u.Gid); err == nil {
			return g.Name
		}
	}
	return ""
}

// IsDarwin reports macOS.
func IsDarwin() bool { return runtime.GOOS == "darwin" }

var argsRe = regexp.MustCompile(`(spawn|watch)_agent|crew (spawn|watch)`)

// PIDAlive reports whether pid is a live spawn or watch process of the plugin — a reused PID is not.
func PIDAlive(pid string) bool {
	if _, err := strconv.Atoi(strings.TrimSpace(pid)); err != nil {
		return false
	}
	out, err := shell.Output("ps", "-o", "args=", "-p", strings.TrimSpace(pid))
	return err == nil && argsRe.MatchString(out)
}

// ModeString is "<octal perm> <owner>:<group>", as stat prints it.
func ModeString(path string) (perm string, full string, err error) {
	fi, err := os.Stat(path)
	if err != nil {
		return "", "", err
	}
	perm = strconv.FormatUint(uint64(fi.Mode().Perm()), 8)
	owner, group := ownerGroup(fi)
	return perm, fmt.Sprintf("%s %s:%s", perm, owner, group), nil
}
