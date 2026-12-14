package meetingsvc

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestProcessorConvertDiscoversSegmentOutputPattern(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	source := filepath.Join(dir, "source.ogg")
	if err := os.WriteFile(source, []byte("test audio"), 0o600); err != nil {
		t.Fatalf("write source: %v", err)
	}

	ffmpeg := filepath.Join(dir, "fake-ffmpeg.sh")
	script := `#!/bin/sh
for output do :; done
printf 'RIFF....WAVEfmt ' > "${output%\%03d.wav}000.wav"
`
	if err := os.WriteFile(ffmpeg, []byte(script), 0o700); err != nil {
		t.Fatalf("write fake ffmpeg: %v", err)
	}

	processor := NewProcessor(nil, nil, nil, 24*1024*1024, ffmpeg)
	chunks, err := processor.convert(context.Background(), source, dir)
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	if len(chunks) != 1 {
		t.Fatalf("chunks = %v, want exactly chunk-000.wav", chunks)
	}
	if filepath.Base(chunks[0]) != "chunk-000.wav" {
		t.Fatalf("chunk = %q, want chunk-000.wav", chunks[0])
	}
}
