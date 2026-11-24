package skillpkg

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"fmt"
	"io"
	"io/fs"
	"path"
	"sort"
	"strings"
)

// DefaultMode is the permission every imported file gets unless something
// says otherwise — a plain data file or template.
const DefaultMode = 0o644

// ExecutableMode is what a file gets when the archive marks it executable or
// it starts with a shebang, so `./scripts/build.py` works in the sandbox
// without a chmod.
const ExecutableMode = 0o755

// ReadZip reads every file of a .zip upload. Directory entries and macOS
// resource forks are skipped; nothing is extracted to disk.
func ReadZip(r io.ReaderAt, size int64) ([]File, error) {
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return nil, fmt.Errorf("%w: the upload is not a readable .zip archive: %v", ErrUnsupportedSource, err)
	}
	files := make([]File, 0, len(zr.File))
	for _, zf := range zr.File {
		if zf.FileInfo().IsDir() {
			continue
		}
		rel, ok := cleanPath(zf.Name)
		if !ok {
			continue
		}
		if zf.UncompressedSize64 > MaxFileSize {
			return nil, fmt.Errorf("%w: %s is larger than %d MiB", ErrTooLarge, rel, MaxFileSize>>20)
		}
		rc, err := zf.Open()
		if err != nil {
			return nil, fmt.Errorf("%w: cannot read %s from the archive: %v", ErrUnsupportedSource, rel, err)
		}
		content, err := readLimited(rc, MaxFileSize)
		_ = rc.Close()
		if err != nil {
			return nil, err
		}
		files = append(files, File{
			Path:    rel,
			Content: content,
			Mode:    modeFor(zf.Mode().Perm(), content),
		})
	}
	return files, nil
}

// ReadTarGz reads a gzipped repository archive — the shape every Git host
// serves at "archive/<ref>.tar.gz". Used instead of shelling out to git so
// the API image needs no git binary and a public repository's files can be
// imported without a checkout.
func ReadTarGz(r io.Reader) ([]File, error) {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return nil, fmt.Errorf("%w: the downloaded archive is not gzip: %v", ErrUnsupportedSource, err)
	}
	defer func() { _ = gz.Close() }()

	tr := tar.NewReader(gz)
	files := make([]File, 0, 32)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%w: cannot read the repository archive: %v", ErrUnsupportedSource, err)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		rel, ok := cleanPath(hdr.Name)
		if !ok {
			continue
		}
		if hdr.Size > MaxFileSize {
			return nil, fmt.Errorf("%w: %s is larger than %d MiB", ErrTooLarge, rel, MaxFileSize>>20)
		}
		content, err := readLimited(tr, MaxFileSize)
		if err != nil {
			return nil, err
		}
		files = append(files, File{
			Path:    rel,
			Content: content,
			Mode:    modeFor(hdr.FileInfo().Mode().Perm(), content),
		})
	}
	return files, nil
}

// Normalize turns a raw file set into an installable skill: it strips the
// single wrapper directory a zipped folder (or a repository archive) usually
// has, drops duplicate and empty paths, enforces the size limits, and
// requires SKILL.md at the resulting root.
//
// Wrapper stripping is the difference between "unzip my-skill.zip" producing
// a skill and producing a skill containing a folder. It only ever removes
// ONE level, and only when every path shares that level — a skill with
// SKILL.md at its own root is left alone.
func Normalize(files []File) ([]File, error) {
	out := make([]File, 0, len(files))
	seen := map[string]bool{}
	total := 0
	for _, f := range files {
		// Re-validate every path here rather than trusting the reader: a zip
		// and a repository archive are already cleaned by ReadZip/ReadTarGz,
		// but a folder upload's paths come straight from the browser.
		p, ok := cleanPath(f.Path)
		if !ok || seen[p] {
			continue
		}
		f.Path = p
		seen[p] = true
		if f.Mode == 0 {
			// A folder upload carries no permission bits, so a shebang has to
			// be what makes its scripts executable — same rule ReadZip and
			// ReadTarGz apply.
			f.Mode = modeFor(0, f.Content)
		}
		total += len(f.Content)
		if len(f.Content) > MaxFileSize {
			return nil, fmt.Errorf("%w: %s is larger than %d MiB", ErrTooLarge, f.Path, MaxFileSize>>20)
		}
		out = append(out, f)
	}
	if len(out) == 0 {
		return nil, ErrEmpty
	}
	out = StripRootDir(out)
	if len(out) > MaxFiles {
		return nil, fmt.Errorf("%w: %d files (the limit is %d)", ErrTooLarge, len(out), MaxFiles)
	}
	if total > MaxTotalSize {
		return nil, fmt.Errorf("%w: %.1f MiB (the limit is %d MiB)", ErrTooLarge, float64(total)/(1<<20), MaxTotalSize>>20)
	}
	if FindManifest(out) == nil {
		return nil, fmt.Errorf("%w: put the skill's manifest at SKILL.md, next to its other files", ErrManifestMissing)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

// FilterPrefix keeps only the files under prefix (a path inside the
// repository, e.g. "skills/pdf-report") and re-roots them at the skill's own
// directory. An empty prefix keeps everything. Returns ErrManifestMissing if
// nothing is left.
func FilterPrefix(files []File, prefix string) ([]File, error) {
	prefix = strings.Trim(strings.TrimSpace(strings.ReplaceAll(prefix, "\\", "/")), "/")
	if prefix == "" || prefix == "." {
		return files, nil
	}
	if _, ok := cleanPath(prefix); !ok {
		return nil, fmt.Errorf("%w: the skill path %q is not a valid relative path", ErrUnsupportedSource, prefix)
	}
	out := make([]File, 0, len(files))
	for _, f := range files {
		rest, ok := strings.CutPrefix(f.Path, prefix+"/")
		if !ok || rest == "" {
			continue
		}
		f.Path = rest
		out = append(out, f)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: nothing under %q", ErrManifestMissing, prefix)
	}
	return out, nil
}

// StripRootDir removes one shared leading directory, if every path has one
// and SKILL.md is not already at the root. A .zip of a folder and every Git
// host's repository archive both wrap their contents in one — the difference
// between importing a skill and importing a folder that contains a skill.
func StripRootDir(files []File) []File {
	if FindManifest(files) != nil {
		return files
	}
	first := ""
	for i, f := range files {
		dir, rest, ok := strings.Cut(f.Path, "/")
		if !ok || rest == "" {
			return files
		}
		if i == 0 {
			first = dir
			continue
		}
		if dir != first {
			return files
		}
	}
	out := make([]File, 0, len(files))
	for _, f := range files {
		f.Path = strings.TrimPrefix(f.Path, first+"/")
		out = append(out, f)
	}
	return out
}

// cleanPath rejects anything that could escape the skill's directory once
// materialized in a sandbox: absolute paths, "..", drive letters, and the
// noise macOS and git leave behind.
func cleanPath(raw string) (string, bool) {
	p := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	p = strings.TrimPrefix(p, "./")
	if p == "" || strings.HasPrefix(p, "/") || strings.Contains(p, "..") {
		return "", false
	}
	// Windows absolute paths and anything with a colon (a drive or an
	// alternate data stream) are not relative paths.
	if strings.Contains(p, ":") {
		return "", false
	}
	// macOS resource forks and git's own directory can appear at any depth
	// once a folder was zipped inside another folder.
	for _, segment := range strings.Split(p, "/") {
		if segment == "__MACOSX" || segment == ".git" {
			return "", false
		}
	}
	if path.Base(p) == ".DS_Store" || path.Base(p) == "Thumbs.db" {
		return "", false
	}
	p = path.Clean(p)
	if p == "." || strings.HasPrefix(p, "../") {
		return "", false
	}
	if len(p) > MaxPathLength || len(strings.Split(p, "/")) > MaxPathDepth {
		return "", false
	}
	return p, true
}

// modeFor decides a file's permission bits from the archive's own mode and,
// failing that, from a shebang — the two ways a skill says "this is meant to
// run".
func modeFor(perm fs.FileMode, content []byte) int {
	if perm&0o111 != 0 {
		return ExecutableMode
	}
	if hasShebang(content) {
		return ExecutableMode
	}
	return DefaultMode
}

// hasShebang reports whether content starts with "#!" — a script the skill
// almost certainly wants to run.
func hasShebang(content []byte) bool {
	return len(content) > 2 && content[0] == '#' && content[1] == '!'
}

// readLimited reads r fully, failing if it holds more than limit bytes, so a
// lying archive header cannot exhaust memory.
func readLimited(r io.Reader, limit int64) ([]byte, error) {
	content, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, fmt.Errorf("%w: cannot read a file from the archive: %v", ErrUnsupportedSource, err)
	}
	if int64(len(content)) > limit {
		return nil, fmt.Errorf("%w: one file in the archive is larger than %d MiB", ErrTooLarge, limit>>20)
	}
	return content, nil
}
