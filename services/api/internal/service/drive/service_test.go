package drivesvc

import (
	"context"
	"errors"
	"sort"
	"testing"
	"time"

	"github.com/google/uuid"

	drivedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/drive"
	drv "github.com/InterstormPRO/interstorm/services/api/internal/platform/drive"
)

// fakeStore is an in-memory drivedom.Repository: the ledger's status rules are
// simple enough to reproduce (queued -> running -> processed/failed/skipped),
// and a test needs the run's own view of them rather than Postgres.
type fakeStore struct {
	connections map[uuid.UUID]*drivedom.Connection
	accounts    map[uuid.UUID]*drivedom.UserAccount
	files       []*drivedom.LedgerFile
	state       *drivedom.NodeState

	insertStatus drivedom.FileStatus
	insertCalls  int
	missingKept  []string
	pausedWith   string
	touched      int
	releasedRuns []uuid.UUID
	processed    map[uuid.UUID]uuid.UUID
	skippedWith  map[uuid.UUID]string
	failedWith   map[uuid.UUID]string
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		connections: make(map[uuid.UUID]*drivedom.Connection),
		accounts:    make(map[uuid.UUID]*drivedom.UserAccount),
		state:       &drivedom.NodeState{},
		processed:   make(map[uuid.UUID]uuid.UUID),
		skippedWith: make(map[uuid.UUID]string),
		failedWith:  make(map[uuid.UUID]string),
	}
}

func (f *fakeStore) ListConnections(context.Context) ([]*drivedom.Connection, error) {
	out := make([]*drivedom.Connection, 0, len(f.connections))
	for _, c := range f.connections {
		out = append(out, c)
	}
	return out, nil
}

func (f *fakeStore) ListConnectionsForProject(_ context.Context, projectID uuid.UUID) ([]*drivedom.Connection, error) {
	out := make([]*drivedom.Connection, 0, len(f.connections))
	for _, c := range f.connections {
		if c.ProjectID == nil || *c.ProjectID == projectID {
			out = append(out, c)
		}
	}
	return out, nil
}

func (f *fakeStore) GetConnection(_ context.Context, id uuid.UUID) (*drivedom.Connection, error) {
	c, ok := f.connections[id]
	if !ok {
		return nil, drivedom.ErrNotFound
	}
	return c, nil
}

func (f *fakeStore) CreateConnection(_ context.Context, w drivedom.Write, createdBy *uuid.UUID) (*drivedom.Connection, error) {
	now := time.Now()
	c := &drivedom.Connection{
		ID: uuid.New(), ProjectID: w.ProjectID, Provider: w.Provider, Name: w.Name,
		CredentialKind: w.CredentialKind, AccountLogin: w.AccountLogin,
		TokenExpiresAt: w.TokenExpiresAt, Status: w.Status,
		CreatedBy: createdBy, CreatedAt: now, UpdatedAt: now,
	}
	if w.CredentialSecret != nil {
		c.CredentialSecret = *w.CredentialSecret
		c.HasCredential = *w.CredentialSecret != ""
	}
	f.connections[c.ID] = c
	return c, nil
}

func (f *fakeStore) UpdateConnection(_ context.Context, id uuid.UUID, w drivedom.Write) (*drivedom.Connection, error) {
	c, ok := f.connections[id]
	if !ok {
		return nil, drivedom.ErrNotFound
	}
	c.Name = w.Name
	c.ProjectID = w.ProjectID
	c.Status = w.Status
	if w.CredentialSecret != nil {
		c.CredentialSecret = *w.CredentialSecret
		c.HasCredential = *w.CredentialSecret != ""
	}
	return c, nil
}

func (f *fakeStore) DeleteConnection(_ context.Context, id uuid.UUID) error {
	if _, ok := f.connections[id]; !ok {
		return drivedom.ErrNotFound
	}
	delete(f.connections, id)
	return nil
}

func (f *fakeStore) SetConnectionStatus(_ context.Context, id uuid.UUID, status drivedom.Status) error {
	if c, ok := f.connections[id]; ok {
		c.Status = status
	}
	return nil
}

func (f *fakeStore) ListUserAccounts(_ context.Context, userID uuid.UUID) ([]*drivedom.UserAccount, error) {
	out := make([]*drivedom.UserAccount, 0, len(f.accounts))
	for _, a := range f.accounts {
		if a.UserID == userID {
			out = append(out, a)
		}
	}
	return out, nil
}

func (f *fakeStore) GetUserAccount(_ context.Context, id uuid.UUID) (*drivedom.UserAccount, error) {
	a, ok := f.accounts[id]
	if !ok {
		return nil, drivedom.ErrNotFound
	}
	return a, nil
}

func (f *fakeStore) CreateUserAccount(_ context.Context, w drivedom.AccountWrite) (*drivedom.UserAccount, error) {
	a := &drivedom.UserAccount{
		ID: uuid.New(), UserID: w.UserID, Provider: w.Provider, Name: w.Name,
		CredentialKind: w.CredentialKind, AccountLogin: w.AccountLogin,
		TokenExpiresAt: w.TokenExpiresAt, Status: w.Status,
	}
	if w.CredentialSecret != nil {
		a.CredentialSecret = *w.CredentialSecret
		a.HasCredential = *w.CredentialSecret != ""
	}
	f.accounts[a.ID] = a
	return a, nil
}

func (f *fakeStore) UpdateUserAccount(_ context.Context, id uuid.UUID, w drivedom.AccountWrite) (*drivedom.UserAccount, error) {
	a, ok := f.accounts[id]
	if !ok {
		return nil, drivedom.ErrNotFound
	}
	a.Name = w.Name
	a.Status = w.Status
	if w.CredentialSecret != nil {
		a.CredentialSecret = *w.CredentialSecret
		a.HasCredential = *w.CredentialSecret != ""
	}
	return a, nil
}

func (f *fakeStore) DeleteUserAccount(_ context.Context, id uuid.UUID) error {
	if _, ok := f.accounts[id]; !ok {
		return drivedom.ErrNotFound
	}
	delete(f.accounts, id)
	return nil
}

func (f *fakeStore) SetUserAccountStatus(_ context.Context, id uuid.UUID, status drivedom.Status) error {
	if a, ok := f.accounts[id]; ok {
		a.Status = status
	}
	return nil
}

func (f *fakeStore) InsertFiles(_ context.Context, nodeID, projectID uuid.UUID, status drivedom.FileStatus, files []drivedom.NewFile) (int, error) {
	f.insertCalls++
	f.insertStatus = status
	known := make(map[string]struct{}, len(f.files))
	for _, file := range f.files {
		known[file.ProviderFileID+"|"+file.Checksum] = struct{}{}
	}
	inserted := 0
	for _, file := range files {
		key := file.ProviderFileID + "|" + file.Checksum
		if _, ok := known[key]; ok {
			continue
		}
		known[key] = struct{}{}
		f.files = append(f.files, &drivedom.LedgerFile{
			ID: uuid.New(), NodeID: nodeID, ProjectID: projectID,
			ProviderFileID: file.ProviderFileID, ProviderPath: file.ProviderPath,
			FileName: file.FileName, Checksum: file.Checksum, SizeBytes: file.SizeBytes,
			Status: status, FirstSeenAt: time.Now(), UpdatedAt: time.Now(),
		})
		inserted++
	}
	return inserted, nil
}

func (f *fakeStore) MarkMissingSkipped(_ context.Context, nodeID uuid.UUID, keep []string, reason string) (int, error) {
	f.missingKept = append([]string(nil), keep...)
	kept := make(map[string]struct{}, len(keep))
	for _, id := range keep {
		kept[id] = struct{}{}
	}
	changed := 0
	for _, file := range f.files {
		if file.NodeID != nodeID || file.Status != drivedom.FileQueued {
			continue
		}
		if _, ok := kept[file.ProviderFileID]; ok {
			continue
		}
		file.Status = drivedom.FileSkipped
		f.skippedWith[file.ID] = reason
		changed++
	}
	return changed, nil
}

func (f *fakeStore) CountFiles(_ context.Context, nodeID uuid.UUID, status drivedom.FileStatus) (int, error) {
	count := 0
	for _, file := range f.files {
		if file.NodeID == nodeID && file.Status == status {
			count++
		}
	}
	return count, nil
}

func (f *fakeStore) ClaimFiles(_ context.Context, nodeID, runID uuid.UUID, limit, maxAttempts int) ([]*drivedom.LedgerFile, error) {
	var claimable []*drivedom.LedgerFile
	for _, file := range f.files {
		if file.NodeID != nodeID {
			continue
		}
		if file.Status == drivedom.FileQueued || (file.Status == drivedom.FileFailed && file.Attempts < maxAttempts) {
			claimable = append(claimable, file)
		}
	}
	sort.SliceStable(claimable, func(i, j int) bool {
		return claimable[i].FirstSeenAt.Before(claimable[j].FirstSeenAt)
	})
	if len(claimable) > limit {
		claimable = claimable[:limit]
	}
	for _, file := range claimable {
		file.Status = drivedom.FileRunning
		file.RunID = &runID
	}
	return claimable, nil
}

func (f *fakeStore) MarkProcessed(_ context.Context, id, attachmentID uuid.UUID) error {
	for _, file := range f.files {
		if file.ID != id {
			continue
		}
		file.Status = drivedom.FileProcessed
		file.TaskAttachmentID = &attachmentID
	}
	f.processed[id] = attachmentID
	return nil
}

func (f *fakeStore) ReleaseRun(_ context.Context, runID uuid.UUID, reason string) error {
	f.releasedRuns = append(f.releasedRuns, runID)
	for _, file := range f.files {
		if file.RunID != nil && *file.RunID == runID && file.Status == drivedom.FileRunning {
			file.Status = drivedom.FileQueued
			f.skippedWith[file.ID] = reason
		}
	}
	return nil
}

func (f *fakeStore) MarkSkipped(_ context.Context, id uuid.UUID, reason string) error {
	for _, file := range f.files {
		if file.ID == id {
			file.Status = drivedom.FileSkipped
		}
	}
	f.skippedWith[id] = reason
	return nil
}

func (f *fakeStore) MarkFailed(_ context.Context, id uuid.UUID, errText string, maxAttempts int) (drivedom.FileStatus, error) {
	var status drivedom.FileStatus
	for _, file := range f.files {
		if file.ID != id {
			continue
		}
		file.Attempts++
		file.LastError = errText
		if file.Attempts >= maxAttempts {
			file.Status = drivedom.FileFailed
		} else {
			file.Status = drivedom.FileQueued
		}
		status = file.Status
	}
	f.failedWith[id] = errText
	return status, nil
}

func (f *fakeStore) RetryFailed(_ context.Context, nodeID uuid.UUID) (int, error) {
	changed := 0
	for _, file := range f.files {
		if file.NodeID == nodeID && file.Status == drivedom.FileFailed {
			file.Status = drivedom.FileQueued
			file.Attempts = 0
			changed++
		}
	}
	return changed, nil
}

func (f *fakeStore) Stats(_ context.Context, nodeID uuid.UUID) (*drivedom.Stats, error) {
	stats := &drivedom.Stats{}
	for _, file := range f.files {
		if file.NodeID != nodeID {
			continue
		}
		switch file.Status {
		case drivedom.FileQueued:
			stats.Queued++
		case drivedom.FileProcessed:
			stats.Processed++
		case drivedom.FileFailed:
			stats.Failed++
		case drivedom.FileSkipped:
			stats.Skipped++
		}
	}
	return stats, nil
}

func (f *fakeStore) GetState(context.Context, uuid.UUID) (*drivedom.NodeState, error) {
	return f.state, nil
}

func (f *fakeStore) TouchPoll(context.Context, uuid.UUID, time.Time) error {
	f.touched++
	return nil
}

func (f *fakeStore) PauseNode(_ context.Context, _ uuid.UUID, reason string) error {
	f.pausedWith = reason
	f.state.PausedReason = reason
	return nil
}

func (f *fakeStore) ClearPause(context.Context, uuid.UUID) error {
	f.state.PausedReason = ""
	return nil
}

// fakeProvider answers listings from a folder -> items map and downloads from
// a path -> bytes map, so a test never touches the network.
type fakeProvider struct {
	folders     map[string][]drv.Item
	downloads   map[string][]byte
	contentType string
	listErr     error
	downloadErr error
	listCalls   []string
	downloadsAt []string
}

func (p *fakeProvider) Account(context.Context, string) (drv.AccountInfo, error) {
	return drv.AccountInfo{Login: "tester"}, nil
}

func (p *fakeProvider) ListPage(_ context.Context, _ drv.Source, path string, offset, limit int) (drv.Page, error) {
	p.listCalls = append(p.listCalls, path)
	if p.listErr != nil {
		return drv.Page{}, p.listErr
	}
	items := p.folders[path]
	total := len(items)
	if offset > len(items) {
		offset = len(items)
	}
	end := offset + limit
	if end > len(items) {
		end = len(items)
	}
	return drv.Page{Items: items[offset:end], Total: total, Offset: offset, Limit: limit}, nil
}

func (p *fakeProvider) Download(_ context.Context, _ drv.Source, item drv.Item, maxBytes int64) ([]byte, string, error) {
	p.downloadsAt = append(p.downloadsAt, item.Path)
	if p.downloadErr != nil {
		return nil, "", p.downloadErr
	}
	data := p.downloads[item.Path]
	if maxBytes > 0 && int64(len(data)) > maxBytes {
		return nil, "", drv.ErrTooLarge
	}
	return data, p.contentType, nil
}

// fakeAttacher stands in for the attachment service and counts what a run
// attached.
type fakeAttacher struct {
	attached []string
	err      error
}

func (a *fakeAttacher) AttachDriveFile(_ context.Context, _, _ uuid.UUID, fileName, _ string, _ []byte) (uuid.UUID, error) {
	if a.err != nil {
		return uuid.Nil, a.err
	}
	a.attached = append(a.attached, fileName)
	return uuid.New(), nil
}

func setup() (*Service, *fakeStore, *fakeProvider, *fakeAttacher) {
	store := newFakeStore()
	provider := &fakeProvider{folders: map[string][]drv.Item{}, downloads: map[string][]byte{}}
	attacher := &fakeAttacher{}
	svc := New(store, nil, provider).WithAttacher(attacher)
	return svc, store, provider, attacher
}

// publicSpec is the node config most tests use: a fully public folder at its
// root, no recursion, no filter.
func publicSpec() drivedom.FolderSpec {
	return drivedom.FolderSpec{Access: drivedom.Access{Mode: drivedom.AccessPublic, PublicKey: "https://disk.yandex.ru/d/abc"}}
}

func publicInput(nodeID uuid.UUID) drivedom.FolderRunInput {
	return drivedom.FolderRunInput{
		NodeID:    nodeID,
		ProjectID: uuid.New(),
		TaskID:    uuid.New(),
		Spec:      publicSpec(),
	}
}

// keepErr asserts that err wraps want.
func keepErr(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("err = %v, want %v", err, want)
	}
}
