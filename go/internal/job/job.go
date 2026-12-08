// Package job knows the job directory: its name, its sandbox, its markers and the signal line (CONTRACT.md §5–6).
package job

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var notName = regexp.MustCompile(`[^A-Za-z0-9.-]`)

// SandboxPrefix is agent-<project>-, the project with every other character as '-'.
func SandboxPrefix(project string) string {
	return "agent-" + notName.ReplaceAllString(project, "-") + "-"
}

// Sandbox maps <jobs>/<YYYYMMDD>/<HHMMSS>-<task>-run-<N> to agent-<project>-<YYYYMMDD>-<HHMMSS>-<N>.
func Sandbox(project, job string) string {
	n := filepath.Base(job)
	hms := n
	if len(n) >= 6 {
		hms = n[:6]
	}
	run := n
	if i := strings.LastIndex(n, "-run-"); i >= 0 {
		run = n[i+len("-run-"):]
	}
	return SandboxPrefix(project) + filepath.Base(filepath.Dir(job)) + "-" + hms + "-" + run
}

// RunningFiles are the .running files of every job under jobDir.
func RunningFiles(jobDir string) []string {
	m, _ := filepath.Glob(filepath.Join(jobDir, "*", "*", ".running"))
	return m
}

// Finished reports whether the job has a .done or .failed marker.
func Finished(job string) bool {
	return exists(filepath.Join(job, ".done")) || exists(filepath.Join(job, ".failed"))
}

// Finish writes the marker first, then removes .running, then appends the signal line.
func Finish(job, class, signalFile string) error {
	if class == "done" {
		if err := touch(filepath.Join(job, ".done")); err != nil {
			return err
		}
	} else {
		appendLine(filepath.Join(job, "error.log"), "classification: "+class)
		if err := touch(filepath.Join(job, ".failed")); err != nil {
			return err
		}
	}
	os.Remove(filepath.Join(job, ".running"))
	return appendLine(signalFile, job)
}

// AppendLog appends one line to the job's error.log.
func AppendLog(job, line string) { appendLine(filepath.Join(job, "error.log"), line) }

func appendLine(file, line string) error {
	f, err := os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString(line + "\n")
	return err
}

func touch(file string) error {
	f, err := os.OpenFile(file, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	return f.Close()
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
