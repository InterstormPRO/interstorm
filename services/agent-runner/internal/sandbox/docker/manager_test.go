package docker

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/moby/moby/api/types/network"
)

// TestSelectContainerIP_PrefersNamedNetworkOverOthers is a regression test
// for the containerIP coin-flip finding in review: a container attached to
// two networks (e.g. this process's own ownNetworkName plus a private
// per-conversation dind network — see Start's insideDocker branch) used to
// get an arbitrary one of their addresses via Go's randomized map
// iteration, which silently broke reachability whenever it picked the
// network this process itself isn't attached to. Constructs the multi-
// network map directly rather than a real container, so this exercises the
// selection rule on its own — no Docker daemon required.
func TestSelectContainerIP_PrefersNamedNetworkOverOthers(t *testing.T) {
	networks := map[string]*network.EndpointSettings{
		"own-network":      {IPAddress: netip.MustParseAddr("172.18.0.5")},
		"conversation-net": {IPAddress: netip.MustParseAddr("172.19.0.7")},
	}

	got, ok := selectContainerIP(networks, "own-network")
	if !ok {
		t.Fatal("selectContainerIP reported no IP found")
	}
	if got != "172.18.0.5" {
		t.Errorf("selectContainerIP with preferredNetwork=%q = %q, want the preferred network's address %q",
			"own-network", got, "172.18.0.5")
	}
}

func TestSelectContainerIP_FallsBackToAnyValidAddressWhenPreferredAbsent(t *testing.T) {
	networks := map[string]*network.EndpointSettings{
		"bridge": {IPAddress: netip.MustParseAddr("172.17.0.3")},
	}

	got, ok := selectContainerIP(networks, "own-network")
	if !ok {
		t.Fatal("selectContainerIP reported no IP found")
	}
	if got != "172.17.0.3" {
		t.Errorf("selectContainerIP with an absent preferred network = %q, want fallback %q", got, "172.17.0.3")
	}
}

func TestSelectContainerIP_EmptyPreferredNetworkAcceptsAnyValidAddress(t *testing.T) {
	networks := map[string]*network.EndpointSettings{
		"bridge": {IPAddress: netip.MustParseAddr("172.17.0.3")},
	}

	got, ok := selectContainerIP(networks, "")
	if !ok {
		t.Fatal("selectContainerIP reported no IP found")
	}
	if got != "172.17.0.3" {
		t.Errorf("selectContainerIP(\"\") = %q, want %q", got, "172.17.0.3")
	}
}

func TestSelectContainerIP_NoValidAddressReturnsFalse(t *testing.T) {
	networks := map[string]*network.EndpointSettings{
		"bridge": {}, // no IPAddress assigned yet
	}

	if _, ok := selectContainerIP(networks, ""); ok {
		t.Error("selectContainerIP should report not-found when no network has a valid address yet")
	}
}

// TestImageConfirmed_UnconfirmedRefReturnsFalse is a regression test for
// the efficiency finding in review: ensureImage called docker.ImageList
// (enumerating every image on the host) on every single sandbox start with
// no caching, even though the image ref is pinned for the process's
// lifetime. These tests exercise the confirmedImages cache directly — the
// surrounding Docker calls (ImageList/ImagePull) need a live daemon and are
// covered by test/e2e instead.
func TestImageConfirmed_UnconfirmedRefReturnsFalse(t *testing.T) {
	m := &Manager{confirmedImages: make(map[string]bool)}
	if m.imageConfirmed("ghcr.io/block/goose:latest") {
		t.Error("imageConfirmed = true for a ref never confirmed")
	}
}

func TestConfirmImage_MakesImageConfirmedReturnTrue(t *testing.T) {
	m := &Manager{confirmedImages: make(map[string]bool)}
	const ref = "ghcr.io/block/goose:latest"

	m.confirmImage(ref)

	if !m.imageConfirmed(ref) {
		t.Error("imageConfirmed = false immediately after confirmImage for the same ref")
	}
}

func TestConfirmImage_DoesNotConfirmADifferentRef(t *testing.T) {
	m := &Manager{confirmedImages: make(map[string]bool)}
	m.confirmImage("ghcr.io/block/goose:latest")

	if m.imageConfirmed("ghcr.io/block/goose:v2") {
		t.Error("imageConfirmed = true for a different ref that was never confirmed")
	}
}

func TestNewManager_StartsWithNoImagesConfirmed(t *testing.T) {
	m, err := NewManager(20000, 100)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	if m.imageConfirmed("ghcr.io/block/goose:latest") {
		t.Error("a freshly-constructed Manager should have no images confirmed yet")
	}
}

// TestSetStateThenPopState_RoundTripsAndForgets is a regression test for
// the Handle-vs-Manager-state split this package's own doc comment on
// handleState explains: state set for a container ID must come back out
// exactly once (from Stop, via popState) and not linger afterward — a
// leftover entry would be silently reused (or silently leaked) if a
// container ID were ever reissued, which Docker doesn't in practice but
// the map's own contract shouldn't quietly rely on that.
func TestSetStateThenPopState_RoundTripsAndForgets(t *testing.T) {
	m := &Manager{state: make(map[string]handleState)}
	want := handleState{hostPort: 32941}
	m.setState("container-1", want)

	got := m.popState("container-1")
	if got != want {
		t.Errorf("popState = %+v, want %+v", got, want)
	}

	if again := m.popState("container-1"); again != (handleState{}) {
		t.Errorf("popState after the entry was already popped = %+v, want the zero value", again)
	}
}

// stdoutFrame/stderrFrame are the two stream-type values stdcopy writes into
// byte 0 of every multiplexed frame header — named here rather than spelled
// as magic numbers in the fixtures below.
const (
	stdoutFrame byte = 1
	stderrFrame byte = 2
)

// encodeExecFrame builds one Docker multiplexed frame, the wire format a
// non-TTY exec attach stream carries: an 8-byte header (stream type, three
// zero bytes, big-endian payload length) followed by the payload. Written by
// hand instead of via stdcopy.NewStdWriter so these tests assert against the
// format the daemon actually produces rather than against whatever another
// helper in the same package happens to emit.
func encodeExecFrame(streamType byte, payload string) []byte {
	header := make([]byte, 8)
	header[0] = streamType
	binary.BigEndian.PutUint32(header[4:], uint32(len(payload)))
	return append(header, payload...)
}

// TestCopyExecStreamReadsMultiplexedOutput is the happy path: both stdout and
// stderr frames land in the one returned string, in arrival order, since
// Exec's callers only ever want combined output. The reader is a plain
// in-memory buffer, so there is nothing for the cancel hook to tear down.
func TestCopyExecStreamReadsMultiplexedOutput(t *testing.T) {
	in := append(encodeExecFrame(stdoutFrame, "out line\n"), encodeExecFrame(stderrFrame, "err line\n")...)

	got, err := copyExecStream(context.Background(), bytes.NewReader(in), func() {})
	if err != nil {
		t.Fatalf("copyExecStream: %v", err)
	}
	if want := "out line\nerr line\n"; got != want {
		t.Errorf("copyExecStream = %q, want %q", got, want)
	}
}

// blockedExecStream never yields to a reader until its own Close is called —
// the shape of a hijacked exec connection whose process hangs. That close is
// exactly what the cancellation tests below assert copyExecStream performs,
// and closeOnce keeps it idempotent, since the surrounding Exec also closes
// the attach result through its own defer.
type blockedExecStream struct {
	closed    chan struct{}
	closeOnce sync.Once
}

func (s *blockedExecStream) Read(_ []byte) (int, error) {
	<-s.closed
	return 0, io.ErrClosedPipe
}

func (s *blockedExecStream) Close() {
	s.closeOnce.Do(func() { close(s.closed) })
}

// TestCopyExecStreamUnblocksOnContextCancel is the regression test for the
// environment-start hang: a plain stdcopy.StdCopy blocks on the socket
// regardless of ctx, so a cancelled caller (an expired op timeout, a client
// that hung up) never returned and kept its semaphore slot, DB connection and
// advisory start lock forever. Cancelling ctx must now end the read.
func TestCopyExecStreamUnblocksOnContextCancel(t *testing.T) {
	stream := &blockedExecStream{closed: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() {
		_, err := copyExecStream(ctx, stream, stream.Close)
		done <- err
	}()

	// Give the read time to actually park on the socket before cancelling,
	// otherwise this would pass by finishing before cancellation ever
	// became relevant.
	time.Sleep(20 * time.Millisecond)
	cancel()

	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("copyExecStream after cancel = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("copyExecStream ignored ctx cancellation — the un-cancelled StdCopy hang")
	}
}

// TestCopyExecStreamReturnsPartialOutputOnCancel covers the diagnostic
// contract diagnoseUnready relies on: output read before the stream was torn
// down comes back alongside the error instead of being discarded, so a
// truncated log tail still says something.
func TestCopyExecStreamReturnsPartialOutputOnCancel(t *testing.T) {
	stream := &blockedExecStream{closed: make(chan struct{})}
	frame := encodeExecFrame(stdoutFrame, "first line\n")
	reader := &framedThenBlockedReader{prefix: frame, rest: stream}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan string, 1)
	go func() {
		got, _ := copyExecStream(ctx, reader, stream.Close)
		done <- got
	}()

	time.Sleep(20 * time.Millisecond)
	cancel()

	select {
	case got := <-done:
		if want := "first line\n"; got != want {
			t.Errorf("copyExecStream partial output = %q, want %q", got, want)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("copyExecStream ignored ctx cancellation — the un-cancelled StdCopy hang")
	}
}

// framedThenBlockedReader hands out prefix first, then blocks exactly like the
// stream behind it — a way to have bytes already demultiplexed before the
// cancellation lands.
type framedThenBlockedReader struct {
	prefix []byte
	rest   io.Reader
}

func (r *framedThenBlockedReader) Read(p []byte) (int, error) {
	if len(r.prefix) > 0 {
		n := copy(p, r.prefix)
		r.prefix = r.prefix[n:]
		return n, nil
	}
	return r.rest.Read(p)
}
