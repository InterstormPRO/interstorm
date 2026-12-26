package acpbridge

// These tests cover the two things the port-forward allocator does beyond plain
// SQL: steer around ports the host says are busy (Server.portExcludes →
// AssignHostPort's exclude list) and recover from the race that exclusion can't
// cover — a port free when it was picked and taken by the time the backend
// publishes it (reassignConflictingHostPorts → one rebuilt retry). Both live
// entirely in this file, so the fakes below stand in for the two things they
// touch: the port-forward table and the sandbox backend.

import (
	"context"
	"errors"
	"sort"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/portcheck"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/repository/postgres"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/sandbox"
)

// fakePortForwardStore is a stand-in for postgres.PortForwardRepository: rows
// held in memory, with AssignHostPort reproducing the real query's rule (lowest
// port in range that no other row holds and that exclude doesn't name).
type fakePortForwardStore struct {
	mu     sync.Mutex
	rows   []*postgres.PortForward
	assign [][]int
	releas []uuid.UUID
}

func newFakeStore(rows ...*postgres.PortForward) *fakePortForwardStore {
	return &fakePortForwardStore{rows: rows}
}

func forwardRow(containerPort int, hostPort int) *postgres.PortForward {
	pf := &postgres.PortForward{ID: uuid.New(), Label: "f", ContainerPort: containerPort}
	if hostPort != 0 {
		p := hostPort
		pf.HostPort = &p
	}
	return pf
}

func (f *fakePortForwardStore) ListForEnvironment(_ context.Context, _ uuid.UUID) ([]*postgres.PortForward, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]*postgres.PortForward, 0, len(f.rows))
	for _, row := range f.rows {
		cp := *row
		if row.HostPort != nil {
			v := *row.HostPort
			cp.HostPort = &v
		}
		out = append(out, &cp)
	}
	return out, nil
}

func (f *fakePortForwardStore) AssignHostPort(_ context.Context, id uuid.UUID, rangeStart, rangeEnd int, exclude []int) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.assign = append(f.assign, append([]int(nil), exclude...))

	taken := map[int]bool{}
	for _, p := range exclude {
		taken[p] = true
	}
	for _, row := range f.rows {
		if row.HostPort != nil {
			taken[*row.HostPort] = true
		}
	}
	for port := rangeStart; port <= rangeEnd; port++ {
		if taken[port] {
			continue
		}
		for _, row := range f.rows {
			if row.ID == id {
				p := port
				row.HostPort = &p
			}
		}
		return port, nil
	}
	return 0, errors.New("no free port in range")
}

func (f *fakePortForwardStore) ReleaseHostPort(_ context.Context, id uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.releas = append(f.releas, id)
	for _, row := range f.rows {
		if row.ID == id {
			row.HostPort = nil
		}
	}
	return nil
}

// assigns records the exclude list each AssignHostPort call saw.
func (f *fakePortForwardStore) assigns() [][]int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([][]int(nil), f.assign...)
}

// released records which rows ReleaseHostPort was called for.
func (f *fakePortForwardStore) released() []uuid.UUID {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]uuid.UUID(nil), f.releas...)
}

// stubProbe answers Busy from a canned set, standing in for both real probes.
type stubProbe struct {
	busy map[int]bool
	err  error
}

func (s stubProbe) Busy(context.Context, int, int) (map[int]bool, error) { return s.busy, s.err }

// portsFromMappings flattens a PortMappings set into a sorted host-port list,
// so assertions read as "the set the backend was asked to publish".
func portsFromMappings(mappings []sandbox.PortMapping) []int {
	out := make([]int, 0, len(mappings))
	for _, m := range mappings {
		out = append(out, m.HostPort)
	}
	sort.Ints(out)
	return out
}

// -----------------------------------------------------------------------
// portExcludes / buildPortMappings
// -----------------------------------------------------------------------

func TestPortExcludes_NoProbeMeansNoExclusions(t *testing.T) {
	s := &Server{Log: testLogger(), PortProbe: nil}
	if got := s.portExcludes(context.Background(), 2300, 2399); len(got) != 0 {
		t.Errorf("portExcludes with no probe = %v, want nothing excluded", got)
	}
}

func TestPortExcludes_ProbeFailureIsBestEffort(t *testing.T) {
	// A probe that fails outright must still let the caller assign: excluding
	// nothing is the old, working behaviour, refusing is a broken preview.
	s := &Server{Log: testLogger(), PortProbe: stubProbe{err: errors.New("socket unreachable")}}
	if got := s.portExcludes(context.Background(), 2300, 2399); len(got) != 0 {
		t.Errorf("portExcludes with a failing probe = %v, want nothing excluded", got)
	}
}

func TestBuildPortMappings_AssignsFirstPortTheProbeDidNotClaim(t *testing.T) {
	const start, end = 2300, 2399
	rowA, rowB := forwardRow(4321, 0), forwardRow(5173, 0)
	store := newFakeStore(rowA, rowB)
	s := &Server{
		Log:                   testLogger(),
		PortForwardRepo:       store,
		PortForwardRangeStart: start,
		PortForwardRangeEnd:   end,
		PortProbe:             stubProbe{busy: map[int]bool{2300: true, 2301: true}},
	}

	got := portsFromMappings(s.buildPortMappings(context.Background(), uuid.New(), 0))
	// 2300/2301 are busy on the host, so the two rows land on 2302/2303 — and
	// the second row must not be handed 2302 just because the probe never said
	// it was busy: this call's own first assignment counts.
	if len(got) != 2 || got[0] != 2302 || got[1] != 2303 {
		t.Errorf("buildPortMappings published %v, want [2302 2303]", got)
	}
}

func TestBuildPortMappings_RangeNotConfiguredPublishesNothing(t *testing.T) {
	row := forwardRow(4321, 0)
	store := newFakeStore(row)
	s := &Server{Log: testLogger(), PortForwardRepo: store, PortProbe: stubProbe{}}

	if got := s.buildPortMappings(context.Background(), uuid.New(), 0); len(got) != 0 {
		t.Errorf("buildPortMappings with no configured range = %v, want no mappings", got)
	}
	if len(store.assigns()) != 0 {
		t.Errorf("an unconfigured deployment must never assign a port, got %d AssignHostPort calls", len(store.assigns()))
	}
}

// -----------------------------------------------------------------------
// reassignConflictingHostPorts
// -----------------------------------------------------------------------

func TestReassignConflictingHostPorts_ReleasesOnlyBusyRows(t *testing.T) {
	const start, end = 2300, 2399
	busy := forwardRow(4321, 2301)
	quiet := forwardRow(5173, 2302)
	store := newFakeStore(busy, quiet)
	s := &Server{
		Log:                   testLogger(),
		PortForwardRepo:       store,
		PortForwardRangeStart: start,
		PortForwardRangeEnd:   end,
		PortProbe:             stubProbe{busy: map[int]bool{2301: true}},
	}

	if !s.reassignConflictingHostPorts(context.Background(), uuid.New()) {
		t.Fatal("reassignConflictingHostPorts = false, want true (one row was holding a busy port)")
	}
	released := store.released()
	if len(released) != 1 || released[0] != busy.ID {
		t.Errorf("released %v, want exactly the busy row %v", released, busy.ID)
	}
	if quiet.HostPort == nil || *quiet.HostPort != 2302 {
		t.Errorf("an unconflicting row must keep its port, got %v", quiet.HostPort)
	}
}

func TestReassignConflictingHostPorts_NoCollisionReportsNoRetryNeeded(t *testing.T) {
	store := newFakeStore(forwardRow(4321, 2301))
	s := &Server{
		Log:                   testLogger(),
		PortForwardRepo:       store,
		PortForwardRangeStart: 2300,
		PortForwardRangeEnd:   2399,
		PortProbe:             stubProbe{busy: map[int]bool{}},
	}

	if s.reassignConflictingHostPorts(context.Background(), uuid.New()) {
		t.Error("reassignConflictingHostPorts = true with nothing busy, want false — retrying would rebuild the identical set")
	}
	if len(store.released()) != 0 {
		t.Errorf("released %v, want nothing released", store.released())
	}
}

func TestReassignConflictingHostPorts_NoProbeIsNoOp(t *testing.T) {
	store := newFakeStore(forwardRow(4321, 2301))
	s := &Server{Log: testLogger(), PortForwardRepo: store, PortForwardRangeStart: 2300, PortForwardRangeEnd: 2399}

	if s.reassignConflictingHostPorts(context.Background(), uuid.New()) {
		t.Error("reassignConflictingHostPorts = true with no probe configured, want false")
	}
	if len(store.released()) != 0 {
		t.Errorf("released %v, want nothing released", store.released())
	}
}

// -----------------------------------------------------------------------
// the one-shot retry around a failing backend call
// -----------------------------------------------------------------------

// retryBackend fails the first RestartEnvironmentPorts call with a chosen error
// and succeeds afterwards (or always fails, with alwaysFail set), recording the
// mapping set each call asked for.
type retryBackend struct {
	sandbox.FullBackend
	mu         sync.Mutex
	firstErr   error
	alwaysFail bool
	calls      int
	seen       [][]sandbox.PortMapping
}

func (b *retryBackend) RestartEnvironmentPorts(_ context.Context, _, _ string, cfg sandbox.EnvironmentConfig) (*sandbox.EnvironmentHandle, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls++
	b.seen = append(b.seen, append([]sandbox.PortMapping(nil), cfg.PortMappings...))
	if b.firstErr != nil && (b.alwaysFail || b.calls == 1) {
		return nil, b.firstErr
	}
	return &sandbox.EnvironmentHandle{Backend: "kubernetes", BackendRef: "interstorm-env-x", BaseURL: "http://10.0.0.1:8080"}, nil
}

func (b *retryBackend) history() (int, [][]int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	sets := make([][]int, 0, len(b.seen))
	for _, m := range b.seen {
		sets = append(sets, portsFromMappings(m))
	}
	return b.calls, sets
}

func newRetryServer(store portForwardStore, probe portcheck.Probe, backend sandbox.FullBackend) *Server {
	return &Server{
		Log:                   testLogger(),
		Backend:               "kubernetes",
		SandboxMgr:            backend,
		PortForwardRepo:       store,
		PortForwardRangeStart: 2300,
		PortForwardRangeEnd:   2399,
		PortProbe:             probe,
	}
}

func restartReq() restartEnvironmentPortsRequest {
	return restartEnvironmentPortsRequest{
		EnvironmentID: uuid.NewString(),
		BackendRef:    "interstorm-env-x",
		VolumeRef:     "vol-x",
	}
}

func TestExecuteRestartEnvironmentPorts_RetriesOnceAfterPortCollision(t *testing.T) {
	// The restart fails on a port this deployment had recorded as free; the
	// probe then reports it busy (the create attempt is what revealed it), the
	// row is released, and the second call must go out with a different number.
	taken := forwardRow(4321, 2301)
	store := newFakeStore(taken)
	probe := stubProbe{busy: map[int]bool{2301: true}}
	backend := &retryBackend{firstErr: errors.New("docker: Error response from daemon: port is already allocated")}
	s := newRetryServer(store, probe, backend)

	resp, err := s.ExecuteRestartEnvironmentPorts(context.Background(), restartReq())
	if err != nil {
		t.Fatalf("ExecuteRestartEnvironmentPorts = %v, want the retry to succeed", err)
	}
	calls, sets := backend.history()
	if calls != 2 {
		t.Fatalf("RestartEnvironmentPorts called %d times, want 2 (one retry)", calls)
	}
	if len(sets[1]) != 1 || sets[1][0] == 2301 {
		t.Errorf("retry published %v, want a single reassigned port other than the busy 2301", sets[1])
	}
	if resp.BaseURL == "" {
		t.Error("response lost the handle's BaseURL")
	}
}

func TestExecuteRestartEnvironmentPorts_NonCollisionErrorIsNotRetried(t *testing.T) {
	store := newFakeStore(forwardRow(4321, 2301))
	backend := &retryBackend{firstErr: errors.New("sandbox: image pull failed: no such image")}
	s := newRetryServer(store, stubProbe{busy: map[int]bool{2301: true}}, backend)

	_, err := s.ExecuteRestartEnvironmentPorts(context.Background(), restartReq())
	if err == nil {
		t.Fatal("ExecuteRestartEnvironmentPorts = nil error, want the backend failure surfaced")
	}
	if calls, _ := backend.history(); calls != 1 {
		t.Errorf("RestartEnvironmentPorts called %d times, want exactly 1 — an unrelated failure must not burn a retry", calls)
	}
	if len(store.released()) != 0 {
		t.Errorf("released %v, want no row released for a non-collision failure", store.released())
	}
}

func TestExecuteRestartEnvironmentPorts_StopsRetryingWhenNothingWasReleased(t *testing.T) {
	// A collision the probe can't explain (the host says every recorded port is
	// free) means a retry would publish the identical set, so the failure is
	// returned as-is instead of being attempted twice.
	store := newFakeStore(forwardRow(4321, 2301))
	backend := &retryBackend{firstErr: errors.New("docker: Error response from daemon: port is already allocated")}
	s := newRetryServer(store, stubProbe{busy: map[int]bool{}}, backend)

	_, err := s.ExecuteRestartEnvironmentPorts(context.Background(), restartReq())
	if err == nil {
		t.Fatal("ExecuteRestartEnvironmentPorts = nil error, want the backend failure surfaced")
	}
	if calls, _ := backend.history(); calls != 1 {
		t.Errorf("RestartEnvironmentPorts called %d times, want exactly 1 — no reassignment happened", calls)
	}
}

func TestExecuteRestartEnvironmentPorts_GivesUpAfterSecondCollision(t *testing.T) {
	// Exactly one retry, ever: a host with no free port at all must not be
	// hammered.
	taken := forwardRow(4321, 2301)
	store := newFakeStore(taken)
	backend := &retryBackend{
		firstErr:   errors.New("docker: Error response from daemon: port is already allocated"),
		alwaysFail: true,
	}
	s := newRetryServer(store, stubProbe{busy: map[int]bool{2301: true, 2302: true, 2303: true}}, backend)

	_, err := s.ExecuteRestartEnvironmentPorts(context.Background(), restartReq())
	if err == nil {
		t.Fatal("ExecuteRestartEnvironmentPorts = nil error, want the second failure surfaced")
	}
	if calls, _ := backend.history(); calls != 2 {
		t.Errorf("RestartEnvironmentPorts called %d times, want exactly 2 (one retry, then give up)", calls)
	}
}
