package sitesvc

// The tar transport (growth-plan P1.3). Everything the site service needed inside an
// environment used to be appended to a staging file 64KB of exec argument at a time;
// these tests pin the replacement — one archive, one request — and the name hygiene
// that keeps an archive safe to hand to an extractor.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/google/uuid"

	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
)

// memberNames lists an upload's member names, sorted, for failure messages.
func memberNames(files map[string][]byte) []string {
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func TestBuildTarWritesSortedMembers(t *testing.T) {
	archive, err := buildTar(map[string][]byte{
		"z.txt":   []byte("last"),
		"a.txt":   []byte("first"),
		"m.txt":   []byte("middle"),
		"esc.txt": nil,
	})
	if err != nil {
		t.Fatal(err)
	}
	files := readTarMembers(t, archive)
	if got, want := memberNames(files), []string{"a.txt", "esc.txt", "m.txt", "z.txt"}; !equalStrings(got, want) {
		t.Fatalf("members = %v, want %v", got, want)
	}
	if string(files["a.txt"]) != "first" || string(files["z.txt"]) != "last" {
		t.Fatalf("member contents lost: %v", files)
	}
	// Sorted, fixed-mod-time members mean two runs of the same call write the same
	// bytes: an archive that differs per run cannot be compared or deduplicated.
	again, err := buildTar(map[string][]byte{
		"a.txt": []byte("first"), "m.txt": []byte("middle"), "z.txt": []byte("last"), "esc.txt": nil,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(archive, again) {
		t.Fatal("buildTar is not deterministic")
	}
}

// TestBuildTarCollapsesTraversal: a caller that hands in a name trying to leave the
// destination directory gets it cleaned into the destination instead, so nothing an
// upload carries can be written outside the scratch path.
func TestBuildTarCollapsesTraversal(t *testing.T) {
	archive, err := buildTar(map[string][]byte{"../../etc/passwd": []byte("x")})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := memberNames(readTarMembers(t, archive)), []string{"etc/passwd"}; !equalStrings(got, want) {
		t.Fatalf("members = %v, want %v", got, want)
	}
}

func TestBuildTarRefusesNamelessMember(t *testing.T) {
	for _, name := range []string{"", "/", "."} {
		if _, err := buildTar(map[string][]byte{name: []byte("x")}); !errors.Is(err, sitedom.ErrContentExecFailed) {
			t.Errorf("buildTar(%q) = %v, want ErrContentExecFailed", name, err)
		}
	}
}

// TestUploadFilesReportsTransportFailure: the rejected upload has to surface as the
// same content-failure sentinel the exec path uses, or a caller that maps exec
// errors to a user-readable reason sees nothing.
func TestUploadFilesReportsTransportFailure(t *testing.T) {
	envs := &fakeProvEnvs{env: runningEnv(), copyEr: errors.New("no such container")}
	err := uploadFiles(context.Background(), envs, uuid.New(), envs.env, envScratchDir,
		map[string][]byte{"a.txt": []byte("x")})
	if !errors.Is(err, sitedom.ErrContentExecFailed) {
		t.Fatalf("expected ErrContentExecFailed, got %v", err)
	}
	if !bytes.Contains([]byte(err.Error()), []byte("no such container")) {
		t.Fatalf("the runner's reason was dropped: %v", err)
	}
	if len(envs.copies) != 0 {
		t.Fatalf("a refused upload must not record a delivery: %+v", envs.copies)
	}
}

// TestUploadFilesIsOneRequest is the whole point of the change: three files of any
// size are one call into the environment and zero execs.
func TestUploadFilesIsOneRequest(t *testing.T) {
	envs := &fakeProvEnvs{env: runningEnv()}
	big := bytes.Repeat([]byte("q"), 1<<20)
	if err := uploadFiles(context.Background(), envs, uuid.New(), envs.env, envScratchDir, map[string][]byte{
		"one.b64": big, "two.md": []byte("# hi"), "three.json": []byte("{}"),
	}); err != nil {
		t.Fatal(err)
	}
	if len(envs.copies) != 1 || len(envs.execs) != 0 {
		t.Fatalf("uploads = %d, execs = %d — want 1 upload and no exec", len(envs.copies), len(envs.execs))
	}
	if envs.copies[0].dest != envScratchDir {
		t.Fatalf("destination = %q, want %q", envs.copies[0].dest, envScratchDir)
	}
	if got, want := memberNames(envs.copies[0].files), []string{"one.b64", "three.json", "two.md"}; !equalStrings(got, want) {
		t.Fatalf("members = %v, want %v", got, want)
	}
	if !bytes.Equal(envs.copies[0].files["one.b64"], big) {
		t.Fatal("the payload was truncated in transit")
	}
}

// copySummary renders recorded uploads as "<dest>: <member>(<bytes>), …" so a failed
// count assertion says what actually landed.
func copySummary(copies []envFileCopy) string {
	out := make([]string, 0, len(copies))
	for _, c := range copies {
		members := make([]string, 0, len(c.files))
		for _, name := range memberNames(c.files) {
			members = append(members, fmt.Sprintf("%s(%d)", name, len(c.files[name])))
		}
		out = append(out, c.dest+": "+strings.Join(members, ", "))
	}
	return strings.Join(out, " | ")
}

// equalStrings compares two name lists in order.
func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// readTarMembers unpacks an archive the way a sandbox backend would.
func readTarMembers(t *testing.T, archive []byte) map[string][]byte {
	t.Helper()
	files, err := readTarUpload(bytes.NewReader(archive))
	if err != nil {
		t.Fatalf("unpack archive: %v", err)
	}
	return files
}
