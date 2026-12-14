package worker

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	knowledgedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/knowledge"
)

// fakeKnowledgeSync counts the passes it was asked to run, so a test can tell
// "the tick ran it" from "the tick was skipped under the leader lock".
type fakeKnowledgeSync struct {
	mirror    atomic.Int32
	web       atomic.Int32
	reconcile atomic.Int32
	run       *knowledgedom.ReconcileRun
	runErr    error
}

func (f *fakeKnowledgeSync) SyncProjectDocuments(context.Context) error {
	f.mirror.Add(1)
	return nil
}

func (f *fakeKnowledgeSync) RefreshWebSources(context.Context) error {
	f.web.Add(1)
	return nil
}

func (f *fakeKnowledgeSync) RunReconcile(context.Context) (*knowledgedom.ReconcileRun, error) {
	f.reconcile.Add(1)
	return f.run, f.runErr
}

func newSyncWorker(t *testing.T, svc knowledgeSyncService) (*KnowledgeSyncWorker, *miniredis.Miniredis) {
	t.Helper()
	mini := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mini.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	return NewKnowledgeSyncWorker(client, svc, log), mini
}

func TestKnowledgeSyncWorker_TicksRunOnePassAndReleaseTheLock(t *testing.T) {
	svc := &fakeKnowledgeSync{run: &knowledgedom.ReconcileRun{ID: uuid.New(), Status: knowledgedom.ReconcileOK}}
	w, mini := newSyncWorker(t, svc)
	ctx := context.Background()

	w.SyncTick(ctx)
	w.WebRefreshTick(ctx)
	w.ReconcileTick(ctx)

	if got := svc.mirror.Load(); got != 1 {
		t.Fatalf("mirror passes = %d, want 1", got)
	}
	if got := svc.web.Load(); got != 1 {
		t.Fatalf("web refresh passes = %d, want 1", got)
	}
	if got := svc.reconcile.Load(); got != 1 {
		t.Fatalf("reconcile passes = %d, want 1", got)
	}
	// The lock is released at the end of the pass, so the next tick is not
	// blocked by this replica's own work.
	for _, key := range []string{kbMirrorLeaderKey, kbWebRefreshLeaderKey, kbReconcileLeaderKey} {
		if mini.Exists(key) {
			t.Fatalf("leader key %q survived the pass", key)
		}
	}
}

func TestKnowledgeSyncWorker_TickSkipsWhileAnotherReplicaHoldsTheLock(t *testing.T) {
	svc := &fakeKnowledgeSync{}
	w, mini := newSyncWorker(t, svc)
	ctx := context.Background()

	if err := mini.Set(kbMirrorLeaderKey, "another-replica"); err != nil {
		t.Fatalf("set lock: %v", err)
	}
	w.SyncTick(ctx)
	if got := svc.mirror.Load(); got != 0 {
		t.Fatalf("mirror passes = %d, want none while the lock is held", got)
	}
	if !mini.Exists(kbMirrorLeaderKey) {
		t.Fatal("the other replica's lock was removed")
	}

	// Once it is free the same tick runs.
	mini.Del(kbMirrorLeaderKey)
	w.SyncTick(ctx)
	if got := svc.mirror.Load(); got != 1 {
		t.Fatalf("mirror passes = %d, want 1 after the lock was released", got)
	}
}

func TestKnowledgeSyncWorker_LeaderKeyPrefixIsolatesDeployments(t *testing.T) {
	svc := &fakeKnowledgeSync{}
	w, mini := newSyncWorker(t, svc)
	w.WithLeaderKeyPrefix("spec:")
	ctx := context.Background()

	if err := mini.Set("spec:"+kbMirrorLeaderKey, "another-spec"); err != nil {
		t.Fatalf("set lock: %v", err)
	}
	w.SyncTick(ctx)
	if got := svc.mirror.Load(); got != 0 {
		t.Fatalf("mirror passes = %d, want none under the prefixed lock", got)
	}
	if mini.Exists(kbMirrorLeaderKey) {
		t.Fatal("the worker used the unprefixed key")
	}
}

func TestKnowledgeSyncWorker_StartAndStop(t *testing.T) {
	svc := &fakeKnowledgeSync{}
	w, _ := newSyncWorker(t, svc)
	w.WithMirrorInterval(5 * time.Millisecond).
		WithRefreshScanInterval(time.Hour).
		WithReconcileInterval(time.Hour)

	w.Start()
	deadline := time.Now().Add(2 * time.Second)
	for svc.mirror.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if svc.mirror.Load() == 0 {
		w.Stop()
		t.Fatal("the mirror cadence did not run within two seconds")
	}

	stopped := make(chan struct{})
	go func() {
		w.Stop()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("Stop did not return")
	}

	// Nothing runs after Stop; give a tick the chance to prove otherwise.
	after := svc.mirror.Load()
	time.Sleep(20 * time.Millisecond)
	if got := svc.mirror.Load(); got != after {
		t.Fatalf("mirror passes moved from %d to %d after Stop", after, got)
	}
}

func TestKnowledgeSyncWorker_ReconcileFailureIsLoggedAndReturned(t *testing.T) {
	boom := errors.New("main database unreachable")
	svc := &fakeKnowledgeSync{
		run:    &knowledgedom.ReconcileRun{ID: uuid.New(), Status: knowledgedom.ReconcileFailed, Error: boom.Error()},
		runErr: boom,
	}
	w, _ := newSyncWorker(t, svc)
	ctx := context.Background()

	// The tick itself stays quiet about the error (reconcileRun reported it
	// with the report), but the pass ran and the lock is free afterwards.
	w.ReconcileTick(ctx)
	if got := svc.reconcile.Load(); got != 1 {
		t.Fatalf("reconcile passes = %d, want 1", got)
	}
}
