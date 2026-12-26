package portcheck

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"testing"
)

// The probes are the only place this deployment learns about ports it does not
// own in its own tables, so what matters here is that each one reports real
// occupancy and never invents a conflict: a false "busy" narrows the pool, a
// false "free" costs one retryable create failure.

// listenOnFreePort binds an ephemeral port and returns both the open listener
// and the port number, so a test can ask about a port it knows something holds.
func listenOnFreePort(t *testing.T) (net.Listener, int) {
	t.Helper()
	ln, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Skipf("cannot bind a local TCP socket in this environment: %v", err)
	}
	_, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		_ = ln.Close()
		t.Fatalf("SplitHostPort(%q): %v", ln.Addr(), err)
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		_ = ln.Close()
		t.Fatalf("parse port %q: %v", port, err)
	}
	return ln, n
}

func TestHostBindProbe_ReportsLiveListenerAsBusy(t *testing.T) {
	ln, port := listenOnFreePort(t)
	defer func() { _ = ln.Close() }()

	busy, err := HostBindProbe{}.Busy(context.Background(), port, port)
	if err != nil {
		t.Fatalf("Busy(%d, %d) error = %v", port, port, err)
	}
	if !busy[port] {
		t.Errorf("Busy() = %v, want port %d (held by an open listener) reported busy", busy, port)
	}
}

func TestHostBindProbe_ReportsReleasedPortAsFree(t *testing.T) {
	ln, port := listenOnFreePort(t)
	// Closing first: the probe must follow the release, which is exactly why a
	// stopped environment's own old binding doesn't count against it.
	if err := ln.Close(); err != nil {
		t.Fatalf("close listener: %v", err)
	}

	busy, err := HostBindProbe{}.Busy(context.Background(), port, port)
	if err != nil {
		t.Fatalf("Busy(%d, %d) error = %v", port, port, err)
	}
	if busy[port] {
		t.Errorf("Busy() = %v, want port %d free after its listener was closed", busy, port)
	}
}

func TestHostBindProbe_SkipsUnlistenablePorts(t *testing.T) {
	// Port 0 can't be listened on and must not be reported busy, so a
	// misconfigured range starting at 0 degrades to "nothing busy" instead of
	// "every port busy".
	busy, err := HostBindProbe{}.Busy(context.Background(), 0, 0)
	if err != nil {
		t.Fatalf("Busy(0, 0) error = %v", err)
	}
	if len(busy) != 0 {
		t.Errorf("Busy(0, 0) = %v, want no ports reported", busy)
	}
}

func TestHostBindProbe_StopsOnCancelledContext(t *testing.T) {
	ln, port := listenOnFreePort(t)
	defer func() { _ = ln.Close() }()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := HostBindProbe{}.Busy(ctx, port, port)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Busy(cancelled ctx) error = %v, want context.Canceled", err)
	}
}

// fakeLister is the k8s side of NodePortProbe, standing in for
// internal/sandbox/k8s.Manager without needing a clientset here (the real
// method has its own test in that package).
type fakeLister struct {
	ports map[int]bool
	err   error
	calls int
}

func (f *fakeLister) AllocatedNodePorts(context.Context) (map[int]bool, error) {
	f.calls++
	return f.ports, f.err
}

func TestNodePortProbe_FiltersToListerPortsInsideRange(t *testing.T) {
	l := &fakeLister{ports: map[int]bool{2301: true, 2350: true, 9999: true}}
	busy, err := NodePortProbe{Lister: l}.Busy(context.Background(), 2300, 2399)
	if err != nil {
		t.Fatalf("Busy() error = %v", err)
	}
	if len(busy) != 2 || !busy[2301] || !busy[2350] {
		t.Errorf("Busy() = %v, want exactly {2301, 2350} (9999 is outside the range)", busy)
	}
}

func TestNodePortProbe_NilListerIsNoOp(t *testing.T) {
	busy, err := NodePortProbe{}.Busy(context.Background(), 2300, 2399)
	if err != nil {
		t.Fatalf("Busy() with no lister error = %v", err)
	}
	if len(busy) != 0 {
		t.Errorf("Busy() with no lister = %v, want nothing busy", busy)
	}
}

func TestNodePortProbe_PassesListerErrorThrough(t *testing.T) {
	// The caller must see the failure to log it, and gets no ports back rather
	// than a half-truth it would then exclude.
	sentinel := errors.New("forbidden")
	busy, err := NodePortProbe{Lister: &fakeLister{err: sentinel}}.Busy(context.Background(), 2300, 2399)
	if !errors.Is(err, sentinel) {
		t.Errorf("Busy() error = %v, want %v", err, sentinel)
	}
	if len(busy) != 0 {
		t.Errorf("Busy() = %v on a failed list, want nothing", busy)
	}
}

// stubProbe is a canned Busy answer for Excluded's own tests.
type stubProbe struct {
	busy map[int]bool
	err  error
}

func (s stubProbe) Busy(context.Context, int, int) (map[int]bool, error) { return s.busy, s.err }

func TestExcluded_NilProbeAndDegenerateRangeExcludeNothing(t *testing.T) {
	for _, tc := range []struct {
		name       string
		probe      Probe
		start, end int
	}{
		{"nil probe", nil, 2300, 2399},
		{"reversed range", stubProbe{busy: map[int]bool{2301: true}}, 2399, 2300},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Excluded(context.Background(), tc.probe, tc.start, tc.end)
			if err != nil {
				t.Fatalf("Excluded() error = %v", err)
			}
			if len(got) != 0 {
				t.Errorf("Excluded() = %v, want nothing excluded", got)
			}
		})
	}
}

func TestExcluded_SortsAndClampsToRequestedRange(t *testing.T) {
	got, err := Excluded(context.Background(),
		stubProbe{busy: map[int]bool{2350: true, 2301: true, 9999: true, 1: true}}, 2300, 2399)
	if err != nil {
		t.Fatalf("Excluded() error = %v", err)
	}
	want := []int{2301, 2350}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("Excluded() = %v, want %v (sorted, outside ports dropped)", got, want)
	}
}

func TestExcluded_ReturnsPartialAnswerWithError(t *testing.T) {
	// A probe that both answers and fails must still steer the pick: the caller
	// logs the error and assigns around what it did learn.
	sentinel := errors.New("partial")
	got, err := Excluded(context.Background(), stubProbe{busy: map[int]bool{2302: true}, err: sentinel}, 2300, 2399)
	if !errors.Is(err, sentinel) {
		t.Errorf("Excluded() error = %v, want %v", err, sentinel)
	}
	if fmt.Sprint(got) != "[2302]" {
		t.Errorf("Excluded() = %v, want the ports it did learn about", got)
	}
}

func TestIsPortAllocationError(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want bool
	}{
		{errors.New("docker: create container: Error response from daemon: no such image"), false},
		{errors.New("Error response from daemon: ports are not available: exposing port TCP 0.0.0.0:2300: bind: port is already allocated"), true},
		{errors.New("sandbox/docker: start environment: connect: address already in use"), true},
		{errors.New(`sandbox/k8s: patch environment service: Service "x" is invalid: provided port is already allocated`), true},
		{errors.New("nodePort 2300 is not in the allowed range"), true},
		{errors.New("no space left on device"), false},
		{nil, false},
	} {
		if got := IsPortAllocationError(tc.err); got != tc.want {
			t.Errorf("IsPortAllocationError(%v) = %v, want %v", tc.err, got, tc.want)
		}
	}
}

func TestIsPortAllocationError_SurvivesWrappingAndCase(t *testing.T) {
	wrapped := fmt.Errorf("acpbridge: create environment: %w",
		errors.New("Error Response From Daemon: Port Is Already Allocated"))
	if !IsPortAllocationError(wrapped) {
		t.Error("IsPortAllocationError(wrapped, mixed case) = false, want true")
	}
}
