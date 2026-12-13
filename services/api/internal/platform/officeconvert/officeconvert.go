// Package officeconvert renders Office documents to PDF with the LibreOffice
// binary shipped in the API image.
//
// It backs the in-app preview of the file types a browser cannot display on
// its own (docx/xlsx/pptx and their legacy/ODF siblings): the API converts
// them once, caches the PDF in the object store, and serves that to the
// preview dialog. Everything here is deliberately conservative — a fixed
// input file name, a per-request LibreOffice profile, a bounded number of
// concurrent conversions and a hard per-conversion deadline — because the
// input is user- and agent-supplied content.
package officeconvert

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Sentinel errors callers map to HTTP responses.
var (
	// ErrUnsupportedFormat means the file is not an Office document this
	// package converts (the browser previews those itself).
	ErrUnsupportedFormat = errors.New("officeconvert: unsupported document format")
	// ErrTooLarge means the document exceeds the configured input ceiling;
	// it is offered for download instead.
	ErrTooLarge = errors.New("officeconvert: document exceeds the conversion size limit")
	// ErrUnavailable means the LibreOffice binary is missing from the image.
	ErrUnavailable = errors.New("officeconvert: LibreOffice is not available")
	// ErrTimeout means the conversion did not finish within the deadline.
	ErrTimeout = errors.New("officeconvert: conversion timed out")
	// ErrConversionFailed is any other failure: a non-zero exit, a crash, or
	// no PDF produced.
	ErrConversionFailed = errors.New("officeconvert: conversion failed")
)

// defaultTimeout bounds one conversion. A report-sized document converts in a
// second or two; the margin covers cold starts and large decks.
const defaultTimeout = 60 * time.Second

// maxCapturedOutput caps how much of LibreOffice's combined output is kept for
// error messages (a failing conversion can print a lot).
const maxCapturedOutput = 4 << 10

// officeExtensions is the closed set of formats handed to LibreOffice. Text,
// Markdown, CSV, images and PDF are absent on purpose — the browser renders
// them, or the server serves them inline as they are.
var officeExtensions = map[string]struct{}{
	".doc": {}, ".docx": {}, ".odt": {}, ".rtf": {},
	".xls": {}, ".xlsx": {}, ".ods": {},
	".ppt": {}, ".pptx": {}, ".odp": {},
}

// officeContentTypes mirrors officeExtensions for files whose name lost its
// extension. Values are matched without parameters and lower-cased.
var officeContentTypes = map[string]struct{}{
	"application/msword":                              {},
	"application/vnd.ms-excel":                        {},
	"application/vnd.ms-powerpoint":                   {},
	"application/rtf":                                 {},
	"text/rtf":                                        {},
	"application/vnd.oasis.opendocument.text":         {},
	"application/vnd.oasis.opendocument.spreadsheet":  {},
	"application/vnd.oasis.opendocument.presentation": {},
	"application/vnd.openxmlformats-officedocument.wordprocessingml.document":   {},
	"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":         {},
	"application/vnd.openxmlformats-officedocument.presentationml.presentation": {},
}

// Supports reports whether a file is an Office document this package renders.
// The extension decides first (it is what LibreOffice uses); the content type
// is the fallback for a file whose name has none.
func Supports(fileName, contentType string) bool {
	if _, ok := officeExtension(fileName); ok {
		return true
	}
	base := strings.ToLower(strings.TrimSpace(strings.SplitN(contentType, ";", 2)[0]))
	_, ok := officeContentTypes[base]
	return ok
}

// officeExtension returns the lower-cased extension when it is one of the
// convertible Office formats.
func officeExtension(fileName string) (string, bool) {
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(fileName)))
	if _, ok := officeExtensions[ext]; !ok {
		return "", false
	}
	return ext, true
}

// Config configures a Converter. Zero values fall back to the defaults.
type Config struct {
	// Binary is the LibreOffice executable; empty means "soffice".
	Binary string
	// Timeout is the per-conversion deadline; <= 0 means defaultTimeout.
	Timeout time.Duration
	// MaxBytes rejects larger inputs; <= 0 means no ceiling.
	MaxBytes int64
	// Concurrency is the number of conversions allowed to run at once;
	// <= 0 means 1, capped at 8.
	Concurrency int
}

// Converter runs LibreOffice under a concurrency limit.
type Converter struct {
	binary   string
	timeout  time.Duration
	maxBytes int64
	sem      chan struct{}
	// lookPathErr is set once in New when the binary is missing, so a
	// deployment without LibreOffice answers "unavailable" instead of
	// paying an exec failure per request.
	lookPathErr error
}

// New returns a Converter. It does not start anything; the binary is looked up
// once here so a misconfigured image is detected early.
func New(cfg Config) *Converter {
	binary := cfg.Binary
	if binary == "" {
		binary = "soffice"
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	concurrency := cfg.Concurrency
	if concurrency <= 0 {
		concurrency = 1
	}
	if concurrency > 8 {
		concurrency = 8
	}
	c := &Converter{
		binary:   binary,
		timeout:  timeout,
		maxBytes: cfg.MaxBytes,
		sem:      make(chan struct{}, concurrency),
	}
	if _, err := exec.LookPath(binary); err != nil {
		c.lookPathErr = fmt.Errorf("%w: %q: %v", ErrUnavailable, binary, err)
	}
	return c
}

// Available reports whether the binary was found at construction time.
func (c *Converter) Available() bool {
	return c != nil && c.lookPathErr == nil
}

// Supports implements the preview service's Converter contract.
func (c *Converter) Supports(fileName, contentType string) bool {
	return Supports(fileName, contentType)
}

// Convert renders data (a document named fileName) to PDF.
//
// Only the extension of fileName reaches the filesystem: the input is written
// as "input<ext>" inside a fresh temporary directory, so a crafted file name
// cannot escape the directory or add arguments. Every call gets its own
// LibreOffice profile (-env:UserInstallation) because two processes sharing
// one profile serialise behind a lock, and its own HOME so concurrently
// running instances never touch the same ~/.config.
func (c *Converter) Convert(ctx context.Context, fileName string, data []byte) ([]byte, error) {
	if c == nil || c.lookPathErr != nil {
		return nil, ErrUnavailable
	}
	ext, ok := officeExtension(fileName)
	if !ok {
		return nil, ErrUnsupportedFormat
	}
	if c.maxBytes > 0 && int64(len(data)) > c.maxBytes {
		return nil, ErrTooLarge
	}

	select {
	case c.sem <- struct{}{}:
		defer func() { <-c.sem }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	dir, err := os.MkdirTemp("", "interstorm-office-")
	if err != nil {
		return nil, fmt.Errorf("%w: temp dir: %v", ErrConversionFailed, err)
	}
	defer func() { _ = os.RemoveAll(dir) }()

	input := filepath.Join(dir, "input"+ext)
	if err := os.WriteFile(input, data, 0o600); err != nil {
		return nil, fmt.Errorf("%w: write input: %v", ErrConversionFailed, err)
	}
	profile := filepath.Join(dir, "profile")
	if err := os.MkdirAll(profile, 0o700); err != nil {
		return nil, fmt.Errorf("%w: profile dir: %v", ErrConversionFailed, err)
	}

	runCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, c.binary,
		"--headless",
		"--invisible",
		"--norestore",
		"--nolockcheck",
		"--nodefault",
		"--nofirststartwizard",
		"-env:UserInstallation=file://"+profile,
		"--convert-to", "pdf",
		"--outdir", dir,
		input,
	)
	cmd.Dir = dir
	cmd.Env = envWithHome(dir)
	isolateProcessGroup(cmd)
	// WaitDelay bounds the wait after the deadline fires: a killed wrapper can
	// leave its child holding the output pipes, and without this the call
	// would block until that child exits on its own.
	cmd.WaitDelay = 2 * time.Second

	// The group is killed as soon as the deadline fires, so the real converter
	// (soffice.bin, behind the shell wrapper) dies with the wrapper instead of
	// lingering with the temporary profile open.
	runDone := make(chan struct{})
	go func() {
		select {
		case <-runCtx.Done():
			killProcessGroup(cmd)
		case <-runDone:
		}
	}()
	out, runErr := cmd.CombinedOutput()
	close(runDone)
	if runCtx.Err() != nil {
		killProcessGroup(cmd)
		return nil, fmt.Errorf("%w after %s", ErrTimeout, c.timeout)
	}
	if runErr != nil {
		return nil, fmt.Errorf("%w: %v: %s", ErrConversionFailed, runErr, truncateOutput(out))
	}
	pdf, err := os.ReadFile(filepath.Join(dir, "input.pdf"))
	if err != nil || len(pdf) == 0 {
		// LibreOffice exits 0 on some filter failures; a missing or empty
		// output file is the real signal.
		return nil, fmt.Errorf("%w: no PDF produced: %s", ErrConversionFailed, truncateOutput(out))
	}
	return pdf, nil
}

// envWithHome is the inherited environment with HOME pointing at dir.
//
// Appending a second HOME would not do: the child reads the earliest entry
// when a variable appears twice (glibc's getenv), so the original value would
// silently win and concurrent conversions would share ~/.config.
func envWithHome(dir string) []string {
	env := os.Environ()
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if strings.HasPrefix(kv, "HOME=") {
			continue
		}
		out = append(out, kv)
	}
	return append(out, "HOME="+dir)
}

// truncateOutput keeps error messages bounded and single-line-ish.
func truncateOutput(out []byte) string {
	out = bytes.TrimSpace(out)
	if len(out) > maxCapturedOutput {
		out = out[:maxCapturedOutput]
	}
	return strings.ReplaceAll(string(out), "\n", " | ")
}
