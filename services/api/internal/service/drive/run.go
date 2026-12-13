package drivesvc

import (
	"context"
	"errors"
	"fmt"
	"mime"
	"path"
	"strings"
	"time"

	"github.com/google/uuid"

	drivedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/drive"
	drv "github.com/InterstormPRO/interstorm/services/api/internal/platform/drive"
)

// runFileCap bounds one walk. A published link may hold tens of thousands of
// files; the ledger records the first runFileCap of them and the next run
// continues, so a run always ends inside its time budget.
const runFileCap = 2000

// maxRunErrors caps how many per-file messages one run carries back.
const maxRunErrors = 20

// RunFolder is one drive node run: refresh the ledger from the folder, then
// download and attach up to Portion files the ledger has queued.
func (s *Service) RunFolder(ctx context.Context, in drivedom.FolderRunInput) (*drivedom.FolderRun, error) {
	run := &drivedom.FolderRun{Attached: make([]drivedom.AttachedFile, 0, drivedom.DefaultPortion)}
	if in.RunID == uuid.Nil {
		in.RunID = uuid.New()
	}

	state, err := s.repo.GetState(ctx, in.NodeID)
	if err != nil {
		return nil, err
	}
	if state.Paused() {
		run.Paused = true
		run.PauseReason = state.PausedReason
		return run, drivedom.ErrNodePaused
	}
	if s.attach == nil {
		return nil, errors.New("drive: the attachment service is not configured")
	}

	src, err := s.resolveSource(ctx, uuid.Nil, in.Spec.Access)
	if err != nil {
		return run, s.accessFailure(ctx, in, run, err)
	}
	files, filtered, err := s.walk(ctx, src, in.Spec)
	if err != nil {
		return run, s.accessFailure(ctx, in, run, providerError(err))
	}
	run.Listed = len(files)
	run.Skipped += filtered

	stats, err := s.repo.Stats(ctx, in.NodeID)
	if err != nil {
		return nil, err
	}
	// The first run on a folder with years of history only records what is
	// there: unless the node asks for a backfill, those files become skipped
	// instead of firing a run per file.
	firstRun := stats.Queued+stats.Processed+stats.Failed+stats.Skipped == 0
	status := drivedom.FileQueued
	if firstRun && !in.Backfill {
		status = drivedom.FileSkipped
	}

	newFiles := make([]drivedom.NewFile, 0, len(files))
	keep := make([]string, 0, len(files))
	for _, file := range files {
		newFiles = append(newFiles, drivedom.NewFile{
			ProviderFileID: file.Path,
			ProviderPath:   file.Path,
			FileName:       file.Name,
			Checksum:       file.Checksum,
			SizeBytes:      file.Size,
		})
		keep = append(keep, file.Path)
	}
	if len(newFiles) > 0 {
		inserted, err := s.repo.InsertFiles(ctx, in.NodeID, in.ProjectID, status, newFiles)
		if err != nil {
			return nil, err
		}
		if status == drivedom.FileQueued {
			run.NewlyQueued = inserted
		} else {
			run.Skipped += inserted
		}
	}
	if _, err := s.repo.MarkMissingSkipped(ctx, in.NodeID, keep, "файл удалён или переименован в облаке"); err != nil {
		return nil, err
	}

	if firstRun && !in.Backfill {
		s.touchPoll(ctx, in.NodeID)
		return run, nil
	}

	queued, err := s.repo.CountFiles(ctx, in.NodeID, drivedom.FileQueued)
	if err != nil {
		return nil, err
	}
	if queued > drivedom.MaxQueue {
		reason := fmt.Sprintf("в очереди %d файлов, это больше предела %d — узел приостановлен до разбора очереди", queued, drivedom.MaxQueue)
		s.pauseNode(ctx, in.NodeID, reason)
		run.Paused = true
		run.PauseReason = reason
		return run, nil
	}

	portion := in.Portion
	if portion <= 0 {
		portion = drivedom.DefaultPortion
	}
	if portion > drivedom.MaxPortion {
		portion = drivedom.MaxPortion
	}
	claimed, err := s.repo.ClaimFiles(ctx, in.NodeID, in.RunID, portion, drivedom.MaxAttempts)
	if err != nil {
		return nil, err
	}

	maxBytes := in.Spec.MaxBytes
	if maxBytes <= 0 {
		maxBytes = drivedom.DefaultMaxFileMB << 20
	}
	aborted := false
	for _, file := range claimed {
		if s.processFile(ctx, src, in, run, file, maxBytes) {
			aborted = true
			break
		}
	}
	// Whatever the loop did not finish goes back to the queue rather than
	// staying claimed by this run.
	if err := s.repo.ReleaseRun(ctx, in.RunID, "не обработан в этом запуске"); err != nil {
		s.log.Warn("drive: release run", "node_id", in.NodeID, "err", err)
	}
	if !aborted {
		s.touchPoll(ctx, in.NodeID)
	}
	return run, nil
}

// processFile downloads and attaches one claimed file. It reports true when the
// run has to stop: the node paused, so every remaining file would fail the same
// way.
func (s *Service) processFile(ctx context.Context, src drv.Source, in drivedom.FolderRunInput, run *drivedom.FolderRun, file *drivedom.LedgerFile, maxBytes int64) bool {
	data, contentType, err := s.client.Download(ctx, src, drv.Item{
		Path: file.ProviderFileID,
		Name: file.FileName,
		Size: file.SizeBytes,
	}, maxBytes)
	if err != nil {
		mapped := providerError(err)
		switch {
		case errors.Is(mapped, drivedom.ErrFileTooLarge):
			run.Skipped++
			s.skipFile(ctx, file, fmt.Sprintf("файл больше предела %d МБ", maxBytes>>20))
			return false

		case errors.Is(mapped, drivedom.ErrFolderNotFound):
			// A file deleted between the listing and the download is a skip,
			// not a failure: nothing is wrong with the run.
			run.Skipped++
			s.skipFile(ctx, file, "файл исчез из облака")
			return false

		case errors.Is(mapped, drivedom.ErrAccessRevoked):
			reason := fmt.Sprintf("доступ к облаку отозван: %v", mapped)
			s.pauseNode(ctx, in.NodeID, reason)
			run.Paused = true
			run.PauseReason = reason
			return true
		}
		run.Failed++
		s.failFile(ctx, file, run, mapped)
		return false
	}

	if contentType == "" {
		contentType = mime.TypeByExtension(path.Ext(file.FileName))
	}
	attachmentID, err := s.attach.AttachDriveFile(ctx, in.ProjectID, in.TaskID, file.FileName, contentType, data)
	if err != nil {
		run.Failed++
		s.failFile(ctx, file, run, err)
		return false
	}
	if err := s.repo.MarkProcessed(ctx, file.ID, attachmentID); err != nil {
		s.log.Warn("drive: mark processed", "file_id", file.ID, "err", err)
	}
	run.Attached = append(run.Attached, drivedom.AttachedFile{
		LedgerID:     file.ID,
		FileName:     file.FileName,
		Path:         file.ProviderPath,
		Checksum:     file.Checksum,
		SizeBytes:    file.SizeBytes,
		AttachmentID: attachmentID,
	})
	return false
}

// failFile counts one failed attempt and keeps one message for the run step.
func (s *Service) failFile(ctx context.Context, file *drivedom.LedgerFile, run *drivedom.FolderRun, cause error) {
	status, err := s.repo.MarkFailed(ctx, file.ID, cause.Error(), drivedom.MaxAttempts)
	if err != nil {
		s.log.Warn("drive: mark failed", "file_id", file.ID, "err", err)
	}
	if len(run.Errors) >= maxRunErrors {
		return
	}
	if status == drivedom.FileFailed {
		run.Errors = append(run.Errors, fmt.Sprintf("%s: %v (попытки исчерпаны)", file.FileName, cause))
		return
	}
	run.Errors = append(run.Errors, fmt.Sprintf("%s: %v", file.FileName, cause))
}

// skipFile parks one file with a reason; a busy ledger is not an error.
func (s *Service) skipFile(ctx context.Context, file *drivedom.LedgerFile, reason string) {
	if err := s.repo.MarkSkipped(ctx, file.ID, reason); err != nil {
		s.log.Warn("drive: mark skipped", "file_id", file.ID, "err", err)
	}
}

// accessFailure pauses the node when the folder or the credential is the
// problem — repeating that request every tick cannot start working — and
// returns the error either way.
func (s *Service) accessFailure(ctx context.Context, in drivedom.FolderRunInput, run *drivedom.FolderRun, err error) error {
	switch {
	case errors.Is(err, drivedom.ErrAccessRevoked),
		errors.Is(err, drivedom.ErrFolderNotFound),
		errors.Is(err, drivedom.ErrFolderRequired),
		errors.Is(err, drivedom.ErrAccessInvalid),
		errors.Is(err, drivedom.ErrPublicKeyInvalid),
		errors.Is(err, drivedom.ErrAccountNotOwned),
		errors.Is(err, drivedom.ErrCredentialUnreadable):
		run.Paused = true
		run.PauseReason = err.Error()
		s.pauseNode(ctx, in.NodeID, err.Error())
	}
	return err
}

func (s *Service) pauseNode(ctx context.Context, nodeID uuid.UUID, reason string) {
	if err := s.repo.PauseNode(ctx, nodeID, reason); err != nil {
		s.log.Warn("drive: pause node", "node_id", nodeID, "err", err)
	}
}

func (s *Service) touchPoll(ctx context.Context, nodeID uuid.UUID) {
	if err := s.repo.TouchPoll(ctx, nodeID, time.Now()); err != nil {
		s.log.Warn("drive: touch poll", "node_id", nodeID, "err", err)
	}
}

// Stats is the node panel's ledger summary.
func (s *Service) Stats(ctx context.Context, nodeID uuid.UUID) (*drivedom.Stats, error) {
	return s.repo.Stats(ctx, nodeID)
}

// State is the node panel's pause and last-poll banner.
func (s *Service) State(ctx context.Context, nodeID uuid.UUID) (*drivedom.NodeState, error) {
	return s.repo.GetState(ctx, nodeID)
}

// Retry resumes a paused node and puts its failed files back in the queue.
func (s *Service) Retry(ctx context.Context, nodeID uuid.UUID) (int, error) {
	if err := s.repo.ClearPause(ctx, nodeID); err != nil {
		return 0, err
	}
	return s.repo.RetryFailed(ctx, nodeID)
}

// walk lists the folder, descending into subfolders when the spec asks for it.
// It answers the files that pass the extension filter plus how many were
// filtered out.
func (s *Service) walk(ctx context.Context, src drv.Source, spec drivedom.FolderSpec) ([]drivedom.Entry, int, error) {
	extensions := normalizeExtensions(spec.Extensions)
	maxDepth := 0
	if spec.Recursive {
		maxDepth = drivedom.MaxDepth
	}

	type folder struct {
		path  string
		depth int
	}
	queue := []folder{{path: strings.TrimSpace(spec.Path)}}
	seen := make(map[string]struct{})
	files := make([]drivedom.Entry, 0, 64)
	filtered := 0

	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		if _, ok := seen[current.path]; ok {
			continue
		}
		seen[current.path] = struct{}{}

		offset := 0
		for {
			page, err := s.client.ListPage(ctx, src, current.path, offset, drivedom.PageLimit)
			if err != nil {
				return nil, filtered, err
			}
			for _, item := range page.Items {
				if item.IsDir {
					if current.depth < maxDepth && item.Path != "" {
						queue = append(queue, folder{path: item.Path, depth: current.depth + 1})
					}
					continue
				}
				if item.Name == "" || item.Path == "" {
					continue
				}
				if !matchesExtension(item.Name, extensions) {
					filtered++
					continue
				}
				files = append(files, drivedom.Entry{
					Path:     item.Path,
					Name:     item.Name,
					Checksum: item.Checksum,
					Size:     item.Size,
					Modified: item.Modified,
				})
				if len(files) >= runFileCap {
					return files, filtered, nil
				}
			}
			if len(page.Items) == 0 || len(page.Items) < drivedom.PageLimit {
				break
			}
			offset += len(page.Items)
			if page.Total > 0 && offset >= page.Total {
				break
			}
		}
	}
	return files, filtered, nil
}

// normalizeExtensions turns the node's filter into a set of lowercase
// extensions without dots; an empty set keeps every file.
func normalizeExtensions(values []string) map[string]struct{} {
	if len(values) == 0 {
		return nil
	}
	out := make(map[string]struct{}, len(values))
	for _, value := range values {
		value = strings.ToLower(strings.TrimSpace(value))
		value = strings.TrimPrefix(value, ".")
		if value != "" {
			out[value] = struct{}{}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func matchesExtension(name string, extensions map[string]struct{}) bool {
	if len(extensions) == 0 {
		return true
	}
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(name), "."))
	if ext == "" {
		return false
	}
	_, ok := extensions[ext]
	return ok
}
