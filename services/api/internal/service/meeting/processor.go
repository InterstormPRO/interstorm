package meetingsvc

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"

	meetingdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/meeting"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/stt"
)

const maxMeetingAudioBytes int64 = 2 * 1024 * 1024 * 1024

// Transcriber submits one bounded audio chunk.
type Transcriber interface {
	Transcribe(ctx context.Context, fileName, contentType string, audio io.Reader) (stt.Result, error)
}

// TranscriberProvider resolves the transcription provider for one attempt.
// The provider is admin-managed, so the processor must not capture a client
// at construction time: a changed key, model or endpoint applies to the next
// attempt without a restart.
type TranscriberProvider interface {
	Transcriber(ctx context.Context) (Transcriber, error)
}

// TranscriptionCompleter persists a successful transcript and starts protocol attachment.
type TranscriptionCompleter interface {
	CompleteTranscription(ctx context.Context, meetingID uuid.UUID, transcript string, segments []meetingdom.TranscriptSegment, protocol string) error
}

// Processor downloads meeting audio, converts it to bounded WAV chunks and
// transcribes them sequentially. Only one chunk is held in memory at a time.
type Processor struct {
	artifacts Artifacts
	completer TranscriptionCompleter
	providers TranscriberProvider
	maxUpload int64
	ffmpeg    string
}

// NewProcessor creates a meeting processor. ffmpegPath is injectable for tests.
func NewProcessor(artifacts Artifacts, completer TranscriptionCompleter, providers TranscriberProvider, maxUpload int64, ffmpegPath string) *Processor {
	return &Processor{artifacts: artifacts, completer: completer, providers: providers, maxUpload: maxUpload, ffmpeg: ffmpegPath}
}

// Process performs one transcription attempt. Temporary files are always removed.
func (p *Processor) Process(ctx context.Context, m *meetingdom.Meeting) error {
	if m.RecordingFileID == nil {
		return fmt.Errorf("meeting processor: recording file is missing")
	}
	if p.maxUpload < 1024*1024 {
		return fmt.Errorf("meeting processor: STT upload limit must be at least 1 MiB")
	}
	// Resolve the provider before downloading two gigabytes of audio: an
	// unadministrated provider must fail one attempt with a readable reason.
	if p.providers == nil {
		return fmt.Errorf("meeting processor: %w", meetingdom.ErrSTTNotConfigured)
	}
	transcriber, err := p.providers.Transcriber(ctx)
	if err != nil {
		return fmt.Errorf("meeting processor: %w", err)
	}
	dir, err := os.MkdirTemp("", "interstorm-meeting-stt-*")
	if err != nil {
		return fmt.Errorf("meeting processor: create temp directory: %w", err)
	}
	defer os.RemoveAll(dir)

	source := filepath.Join(dir, "source.ogg")
	if err := p.download(ctx, *m.RecordingFileID, source); err != nil {
		return err
	}
	chunks, err := p.convert(ctx, source, dir)
	if err != nil {
		return err
	}
	if len(chunks) == 0 {
		info, statErr := os.Stat(source)
		if statErr != nil {
			return fmt.Errorf("meeting processor: audio conversion produced no chunks: %w", statErr)
		}
		return fmt.Errorf("meeting processor: audio conversion produced no chunks from %d-byte source", info.Size())
	}

	texts := make([]string, 0, len(chunks))
	segments := make([]meetingdom.TranscriptSegment, 0)
	var offset float64
	for i, chunk := range chunks {
		if err := ctx.Err(); err != nil {
			return err
		}
		file, err := os.Open(chunk)
		if err != nil {
			return fmt.Errorf("meeting processor: open chunk: %w", err)
		}
		result, transcribeErr := transcriber.Transcribe(ctx, fmt.Sprintf("meeting-%03d.wav", i), "audio/wav", file)
		_ = file.Close()
		if transcribeErr != nil {
			return fmt.Errorf("meeting processor: transcribe chunk %d: %w", i+1, transcribeErr)
		}
		if text := strings.TrimSpace(result.Text); text != "" {
			texts = append(texts, text)
		}
		for _, providerSegment := range result.Segments {
			segment := meetingdom.TranscriptSegment{
				Start: providerSegment.Start + offset,
				End:   providerSegment.End + offset,
				Text:  providerSegment.Text,
			}
			if segment.End < segment.Start {
				segment.End = segment.Start
			}
			segments = append(segments, segment)
		}
		duration, err := wavDuration(chunk)
		if err != nil {
			return fmt.Errorf("meeting processor: measure chunk %d: %w", i+1, err)
		}
		if result.Duration > duration {
			duration = result.Duration
		}
		offset += duration
	}
	transcript := strings.TrimSpace(strings.Join(texts, " "))
	if transcript == "" {
		return fmt.Errorf("meeting processor: provider returned an empty transcript")
	}
	if err := p.completer.CompleteTranscription(ctx, m.ID, transcript, segments, ""); err != nil {
		return err
	}
	return nil
}

func (p *Processor) download(ctx context.Context, fileID uuid.UUID, destination string) error {
	reader, _, err := p.artifacts.OpenExistingObject(ctx, fileID)
	if err != nil {
		return fmt.Errorf("meeting processor: open audio: %w", err)
	}
	defer reader.Close()
	file, err := os.Create(destination)
	if err != nil {
		return fmt.Errorf("meeting processor: create audio file: %w", err)
	}
	size, copyErr := io.Copy(file, io.LimitReader(reader, maxMeetingAudioBytes+1))
	closeErr := file.Close()
	if copyErr != nil {
		return fmt.Errorf("meeting processor: download audio: %w", copyErr)
	}
	if closeErr != nil {
		return fmt.Errorf("meeting processor: close audio file: %w", closeErr)
	}
	if size > maxMeetingAudioBytes {
		return fmt.Errorf("meeting processor: audio exceeds 2 GiB safety limit")
	}
	if size == 0 {
		return fmt.Errorf("meeting processor: downloaded audio is empty")
	}
	return nil
}

func (p *Processor) convert(ctx context.Context, source, dir string) ([]string, error) {
	// 16 kHz, mono, signed 16-bit PCM is 32,000 bytes/second. The reserve
	// covers WAV headers and segment-boundary rounding.
	chunkSeconds := int64((p.maxUpload - 64*1024) / 32000)
	if chunkSeconds < 1 {
		return nil, fmt.Errorf("meeting processor: STT upload limit is too small")
	}
	outputPattern := filepath.Join(dir, "chunk-%03d.wav")
	globPattern := filepath.Join(dir, "chunk-*.wav")
	cmd := exec.CommandContext(ctx, p.ffmpeg,
		"-nostdin", "-v", "error", "-i", source,
		"-vn", "-ac", "1", "-ar", "16000", "-c:a", "pcm_s16le",
		"-f", "segment", "-segment_time", fmt.Sprint(chunkSeconds),
		"-reset_timestamps", "1", outputPattern,
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("meeting processor: ffmpeg conversion failed: %w: %s", err, strings.TrimSpace(string(output)))
	}
	chunks, err := filepath.Glob(globPattern)
	if err != nil {
		return nil, fmt.Errorf("meeting processor: list audio chunks: %w", err)
	}
	if len(chunks) == 0 {
		entries, readErr := os.ReadDir(dir)
		if readErr != nil {
			return nil, fmt.Errorf("meeting processor: audio conversion produced no chunks in %s: %w; ffmpeg output: %q", dir, readErr, strings.TrimSpace(string(output)))
		}
		names := make([]string, 0, len(entries))
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		return nil, fmt.Errorf("meeting processor: audio conversion produced no chunks in %s (files %v); ffmpeg output: %q", dir, names, strings.TrimSpace(string(output)))
	}
	for _, chunk := range chunks {
		info, err := os.Stat(chunk)
		if err != nil {
			return nil, fmt.Errorf("meeting processor: stat audio chunk: %w", err)
		}
		if info.Size() > p.maxUpload {
			return nil, fmt.Errorf("meeting processor: converted chunk %s exceeds upload limit", filepath.Base(chunk))
		}
	}
	return chunks, nil
}

func wavDuration(path string) (float64, error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer file.Close()
	header := make([]byte, 12)
	if _, err := io.ReadFull(file, header); err != nil {
		return 0, err
	}
	if string(header[:4]) != "RIFF" || string(header[8:12]) != "WAVE" {
		return 0, fmt.Errorf("not a RIFF/WAVE file")
	}
	for {
		var chunkHeader [8]byte
		if _, err := io.ReadFull(file, chunkHeader[:]); err != nil {
			return 0, err
		}
		size := binary.LittleEndian.Uint32(chunkHeader[4:8])
		if string(chunkHeader[:4]) == "data" {
			return float64(size) / 32000, nil
		}
		if _, err := file.Seek(int64(size)+(int64(size)%2), io.SeekCurrent); err != nil {
			return 0, err
		}
	}
}

// RetryDelay returns the bounded automatic retry schedule: 1m, 5m, 15m.
func RetryDelay(attempt int) time.Duration {
	switch attempt {
	case 1:
		return time.Minute
	case 2:
		return 5 * time.Minute
	default:
		return 15 * time.Minute
	}
}
