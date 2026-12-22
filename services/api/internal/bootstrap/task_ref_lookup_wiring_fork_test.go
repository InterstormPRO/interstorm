package bootstrap

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The task service skips the sprint and assignee checks when the lookups were
// never wired, so an unwired service answers a cross-project reference with a
// plain success. Unit tests cannot see that: they build the service directly and
// pass their own fakes. Upstream pins the wiring with a Docker e2e test, which
// needs a daemon, so this pins the same fact in the wiring itself, in the
// fork's source-comparison style (apierr's mail_codes_web_sync_test, iam's
// platform_roots_sync_test). Argument types already guard a swapped call: the
// sprint and member repositories are different interfaces.
func TestTaskServiceIsWiredWithReferenceLookups(t *testing.T) {
	lookups := regexp.MustCompile(`\.WithReferenceLookups\(([A-Za-z0-9_]+), ?([A-Za-z0-9_]+)\)`)
	found := 0
	err := filepath.Walk(".", func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		src, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		for _, line := range strings.Split(string(src), "\n") {
			if !strings.Contains(line, "tasksvc.New(") {
				continue
			}
			found++
			m := lookups.FindStringSubmatch(line)
			if m == nil {
				t.Errorf("%s builds a task service without reference lookups, so a cross-project sprint or assignee would pass: %s", path, strings.TrimSpace(line))
				continue
			}
			if m[1] == m[2] {
				t.Errorf("%s wires the same repository as both the sprint and the member lookup: %s", path, m[1])
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk bootstrap: %v", err)
	}
	// Guards the check itself: a renamed constructor would leave the loop above
	// with nothing to say.
	if found == 0 {
		t.Fatal("no tasksvc.New( in internal/bootstrap: the task service is now wired elsewhere, update this test")
	}
}
