package job

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The sandbox name is agent-<project>-<day>-<time>-<N>, any character sbx refuses in the project as '-'.
func TestSandbox(t *testing.T) {
	for _, c := range []struct{ project, job, want string }{
		{"go-commander", "/h/.crew/go-commander/jobs/20261129/232555-task-001-001-02-run-001", "agent-go-commander-20261129-232555-001"},
		{"smoke_test x", "/j/20261117/000414-go-build-env-run-012", "agent-smoke-test-x-20261117-000414-012"},
		{"p", "/j/20261117/000414-a-run-b-run-003", "agent-p-20261117-000414-003"},
	} {
		if got := Sandbox(c.project, c.job); got != c.want {
			t.Errorf("%s %s: got %s, want %s", c.project, c.job, got, c.want)
		}
		if !strings.HasPrefix(Sandbox(c.project, c.job), SandboxPrefix(c.project)) {
			t.Errorf("%s: name outside its prefix", c.project)
		}
	}
}

// Finish writes the marker, removes .running and appends one signal line; a failure also logs its classification.
func TestFinish(t *testing.T) {
	for _, class := range []string{"done", "timeout"} {
		t.Run(class, func(t *testing.T) {
			d := t.TempDir()
			sig := filepath.Join(d, "signal")
			j := filepath.Join(d, "jobs", "20261201", "000000-x-run-001")
			os.MkdirAll(j, 0o755)
			os.WriteFile(filepath.Join(j, ".running"), []byte("1\n"), 0o644)
			if err := Finish(j, class, sig); err != nil {
				t.Fatal(err)
			}
			marker := ".failed"
			if class == "done" {
				marker = ".done"
			}
			if _, err := os.Stat(filepath.Join(j, marker)); err != nil || !Finished(j) {
				t.Errorf("no %s", marker)
			}
			if len(RunningFiles(filepath.Join(d, "jobs"))) != 0 {
				t.Error(".running left")
			}
			if b, _ := os.ReadFile(sig); string(b) != j+"\n" {
				t.Errorf("signal %q", b)
			}
			log, _ := os.ReadFile(filepath.Join(j, "error.log"))
			if (class != "done") != strings.Contains(string(log), "classification: "+class) {
				t.Errorf("error.log %q", log)
			}
		})
	}
}
