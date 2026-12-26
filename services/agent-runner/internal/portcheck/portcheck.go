// Package portcheck answers one question for the static-environment port
// allocator: which host ports can this deployment not publish on right now.
//
// The database is the authority on which ports belong to which port-forward row
// (see internal/repository/postgres.PortForwardRepository.AssignHostPort), but
// it cannot see the host: another process listening there, a container outside
// this deployment publishing a -p binding, or a Kubernetes Service holding a
// NodePort all leave no trace in the row. Those are exactly the cases that make
// Docker fail a container create with "port is already allocated", so the
// allocator asks a Probe for the ports held outside the database and excludes
// them from the candidate set.
//
// Every probe here is best effort by design. A port the deployment owns in the
// database but not on the host is still a valid pick (the container is stopped,
// its binding released), and a port the probe cannot enumerate is treated as
// free rather than as a reason to refuse assigning anything: a preview that
// happens to collide and needs one retry beats an environment with no published
// port at all.
package portcheck

import (
	"context"
	"fmt"
	"net"
	"sort"
	"strings"
)

// Probe reports the ports inside [start, end] that are already held on this
// host by something the port-forward table does not know about. A nil Probe, a
// Probe returning an error, and a Probe returning nothing all mean the same
// thing to the caller: no extra ports are excluded.
type Probe interface {
	Busy(ctx context.Context, start, end int) (map[int]bool, error)
}

// Excluded returns the busy ports of [start, end] as a sorted slice ready to be
// handed to AssignHostPort/AssignSSHPort as their exclude list. A nil probe —
// the default for a deployment that never wired one, and for every test —
// excludes nothing. Probe failures are returned alongside the (possibly
// partial) result so the caller can log them without failing the assignment:
// the whole point of the exclude list is to steer a choice, not to gate it.
func Excluded(ctx context.Context, probe Probe, start, end int) ([]int, error) {
	if probe == nil || end < start {
		return nil, nil
	}
	busy, err := probe.Busy(ctx, start, end)
	if len(busy) == 0 {
		return nil, err
	}
	out := make([]int, 0, len(busy))
	for port := range busy {
		if port >= start && port <= end {
			out = append(out, port)
		}
	}
	sort.Ints(out)
	return out, err
}

// HostBindProbe is the docker backend's probe: it asks the kernel, one bind
// attempt per port, on the address Docker publishes on. Trying to listen is the
// only way to see both classes of conflict at once — a foreign process holding
// the port, and a docker-proxy binding published by a container this deployment
// did not create — and it never lies about a port the daemon has already
// released, because the binding goes away with the container.
type HostBindProbe struct {
	// BindAddr is the address the backend binds published ports to, matching
	// sandbox/docker's own 0.0.0.0. Empty uses 0.0.0.0.
	BindAddr string
}

// Busy implements Probe.
func (p HostBindProbe) Busy(ctx context.Context, start, end int) (map[int]bool, error) {
	addr := p.BindAddr
	if addr == "" {
		addr = "0.0.0.0"
	}
	busy := make(map[int]bool)
	for port := start; port <= end; port++ {
		if port < 1 || port > 65535 {
			continue
		}
		if err := ctx.Err(); err != nil {
			return busy, err
		}
		ln, err := net.Listen("tcp", fmt.Sprintf("%s:%d", addr, port))
		if err != nil {
			// Anything that refused the bind is held: EADDRINUSE from another
			// listener, EACCES from a privileged port the daemon (but not this
			// unprivileged process) could still take. The second is why this
			// probe only ever runs over the configured range — a range that
			// starts below 1024 would come back wholly "busy" here.
			busy[port] = true
			continue
		}
		_ = ln.Close()
	}
	return busy, nil
}

// NodePortLister is the Kubernetes side, implemented by the sandbox manager
// (see internal/sandbox/k8s.Manager.AllocatedNodePorts): it lists what the
// cluster has already handed out in the sandbox namespace.
type NodePortLister interface {
	AllocatedNodePorts(ctx context.Context) (map[int]bool, error)
}

// NodePortProbe is the kubernetes backend's probe. A NodePort collision is a
// Service create/update failure there, and the cluster's own allocator only
// avoids ports it knows about — an explicitly requested NodePort that a foreign
// workload grabbed first between assignments is exactly what this catches.
// Cross-namespace conflicts are out of its view (that would need cluster-wide
// list rights); those stay covered by the caller's retry-on-failure path.
type NodePortProbe struct {
	Lister NodePortLister
}

// Busy implements Probe. A nil Lister — a deployment whose backend doesn't
// expose the lister — reports nothing rather than failing the assignment.
func (p NodePortProbe) Busy(ctx context.Context, start, end int) (map[int]bool, error) {
	if p.Lister == nil {
		return nil, nil
	}
	ports, err := p.Lister.AllocatedNodePorts(ctx)
	if err != nil {
		return nil, err
	}
	busy := make(map[int]bool, len(ports))
	for port := range ports {
		if port >= start && port <= end {
			busy[port] = true
		}
	}
	return busy, nil
}

// portAllocationMarkers are the strings the two backends' publish failures
// contain. Docker's daemon reports "port is already allocated" / "address
// already in use" (the latter also from the kernel when the binding is refused
// at container start), and the Kubernetes API server refuses a taken or
// out-of-band NodePort with "provided port is already allocated" or a
// NodePort-range validation error naming the port. Matched case-insensitively
// because the daemon and the API server do not agree on capitalisation and both
// wrap the message in their own prefix.
var portAllocationMarkers = []string{
	"port is already allocated",
	"address already in use",
	"provided port is already allocated",
	"nodeport", // "provided port is not within the valid range" / nodePort conflicts
}

// IsPortAllocationError reports whether err looks like the backend failing to
// publish a host port rather than something genuinely wrong with the
// environment. Only used to decide whether re-assigning the conflicting ports
// and retrying once is worth it, so a false negative costs one extra error
// message and a false positive costs one wasted retry.
func IsPortAllocationError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, marker := range portAllocationMarkers {
		if strings.Contains(msg, marker) {
			return true
		}
	}
	return false
}
