package skillpkg

import (
	"archive/zip"
	"bytes"
	"errors"
	"testing"
)

func TestParseManifest(t *testing.T) {
	tests := []struct {
		name     string
		content  string
		wantName string
		wantDesc string
		wantVer  string
		wantErr  error
	}{
		{
			name:     "full frontmatter",
			content:  "---\nname: pdf-report\ndescription: Build a PDF report\nversion: 2.1.0\n---\n\n# Body\n",
			wantName: "pdf-report",
			wantDesc: "Build a PDF report",
			wantVer:  "2.1.0",
		},
		{
			name:     "version defaults",
			content:  "---\nname: pdf-report\ndescription: Build a PDF\n---\nBody\n",
			wantName: "pdf-report",
			wantDesc: "Build a PDF",
			wantVer:  DefaultVersion,
		},
		{
			name:    "missing frontmatter",
			content: "# Just markdown\n",
			wantErr: ErrManifestInvalid,
		},
		{
			name:    "missing name",
			content: "---\ndescription: no name\n---\n",
			wantErr: ErrManifestInvalid,
		},
		{
			name:    "name with a slash",
			content: "---\nname: ../escape\n---\n",
			wantErr: ErrManifestInvalid,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, err := ParseManifest([]byte(tc.content))
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("ParseManifest error = %v, want %v", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseManifest: %v", err)
			}
			if m.Name != tc.wantName || m.Description != tc.wantDesc || m.Version != tc.wantVer {
				t.Fatalf("manifest = %+v, want name=%q description=%q version=%q", m, tc.wantName, tc.wantDesc, tc.wantVer)
			}
		})
	}
}

func TestNormalizeStripsOneWrapperDirectory(t *testing.T) {
	files := []File{
		{Path: "pdf-report/SKILL.md", Content: []byte("---\nname: pdf-report\n---\n")},
		{Path: "pdf-report/scripts/report.py", Content: []byte("#!/usr/bin/env python3\n")},
		{Path: "pdf-report/templates/report.docx", Content: []byte("PK\x03\x04")},
	}
	out, err := Normalize(files)
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	paths := make([]string, 0, len(out))
	for _, f := range out {
		paths = append(paths, f.Path)
	}
	want := []string{"SKILL.md", "scripts/report.py", "templates/report.docx"}
	if len(paths) != len(want) {
		t.Fatalf("paths = %v, want %v", paths, want)
	}
	for i := range want {
		if paths[i] != want[i] {
			t.Fatalf("paths = %v, want %v", paths, want)
		}
	}
	// The shebang marks the script executable even though the archive had no
	// permission bits.
	for _, f := range out {
		wantMode := DefaultMode
		if f.Path == "scripts/report.py" {
			wantMode = ExecutableMode
		}
		if f.Mode != wantMode {
			t.Errorf("%s mode = %o, want %o", f.Path, f.Mode, wantMode)
		}
	}
}

func TestNormalizeRejectsEscapingPaths(t *testing.T) {
	files := []File{
		{Path: "../evil.py", Content: []byte("x")},
		{Path: "/etc/passwd", Content: []byte("x")},
		{Path: "C:evil.py", Content: []byte("x")},
		{Path: ".git/config", Content: []byte("x")},
		{Path: "helper.py", Content: []byte("x")},
	}
	out, err := Normalize(files)
	if !errors.Is(err, ErrManifestMissing) {
		t.Fatalf("Normalize error = %v, want ErrManifestMissing (every unsafe path dropped)", err)
	}
	if out != nil {
		t.Fatalf("Normalize returned files %v on error", out)
	}
}

func TestNormalizeRequiresManifest(t *testing.T) {
	_, err := Normalize([]File{{Path: "scripts/run.py", Content: []byte("x")}})
	if !errors.Is(err, ErrManifestMissing) {
		t.Fatalf("Normalize error = %v, want ErrManifestMissing", err)
	}
	_, err = Normalize([]File{{Path: "SKILL.md", Content: []byte("---\nname: x\n---\n")}, {Path: "big.bin", Content: bytes.Repeat([]byte("x"), MaxFileSize+1)}})
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("Normalize error = %v, want ErrTooLarge", err)
	}
}

func TestReadZipSkipsNoise(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	write := func(name, content string) {
		t.Helper()
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	write("my-skill/SKILL.md", "---\nname: my-skill\n---\n")
	write("my-skill/__MACOSX/._SKILL.md", "junk")
	write("my-skill/.DS_Store", "junk")
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}

	files, err := ReadZip(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatalf("ReadZip: %v", err)
	}
	if len(files) != 1 || files[0].Path != "my-skill/SKILL.md" {
		t.Fatalf("files = %+v, want only my-skill/SKILL.md", files)
	}
	if _, err := Normalize(files); err != nil {
		t.Fatalf("Normalize after ReadZip: %v", err)
	}
}

func TestFilterPrefixReroots(t *testing.T) {
	files := []File{
		{Path: "README.md", Content: []byte("x")},
		{Path: "skills/pdf-report/SKILL.md", Content: []byte("---\nname: pdf-report\n---\n")},
		{Path: "skills/pdf-report/scripts/report.py", Content: []byte("x")},
	}
	out, err := FilterPrefix(files, "skills/pdf-report")
	if err != nil {
		t.Fatalf("FilterPrefix: %v", err)
	}
	if len(out) != 2 || out[0].Path != "SKILL.md" || out[1].Path != "scripts/report.py" {
		t.Fatalf("out = %+v, want SKILL.md + scripts/report.py", out)
	}
	if _, err := FilterPrefix(files, "skills/missing"); !errors.Is(err, ErrManifestMissing) {
		t.Fatalf("FilterPrefix missing prefix error = %v", err)
	}
}

func TestParseRepoURLAndArchiveURL(t *testing.T) {
	tests := []struct {
		repo        string
		wantHost    string
		wantRepo    string
		wantArchive string
	}{
		{
			repo:        "https://github.com/org/skills",
			wantHost:    "github.com",
			wantRepo:    "skills",
			wantArchive: "https://github.com/org/skills/archive/main.tar.gz",
		},
		{
			repo:        "https://gitlab.com/group/sub/skills.git",
			wantHost:    "gitlab.com",
			wantRepo:    "skills",
			wantArchive: "https://gitlab.com/group/sub/skills/-/archive/main/skills-main.tar.gz",
		},
		{
			repo:        "https://bitbucket.org/team/skills",
			wantHost:    "bitbucket.org",
			wantRepo:    "skills",
			wantArchive: "https://bitbucket.org/team/skills/get/main.tar.gz",
		},
	}
	for _, tc := range tests {
		t.Run(tc.wantHost, func(t *testing.T) {
			ref, err := ParseRepoURL(tc.repo)
			if err != nil {
				t.Fatalf("ParseRepoURL(%q): %v", tc.repo, err)
			}
			if ref.Host != tc.wantHost || ref.Repo != tc.wantRepo {
				t.Fatalf("ref = %+v, want host=%q repo=%q", ref, tc.wantHost, tc.wantRepo)
			}
			got, err := ref.ArchiveURL("main")
			if err != nil {
				t.Fatalf("ArchiveURL: %v", err)
			}
			if got != tc.wantArchive {
				t.Fatalf("ArchiveURL = %q, want %q", got, tc.wantArchive)
			}
		})
	}

	for _, bad := range []string{
		"http://github.com/org/skills",
		"https://example.com/org/skills",
		"https://github.com/skills",
		"https://user:pass@github.com/org/skills",
	} {
		if _, err := ParseRepoURL(bad); !errors.Is(err, ErrUnsupportedSource) {
			t.Errorf("ParseRepoURL(%q) error = %v, want ErrUnsupportedSource", bad, err)
		}
	}
}
