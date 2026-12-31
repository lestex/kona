package cluster

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/lestex/kona/internal/distro"
	"github.com/lestex/kona/internal/state"
)

// uploadsHint points at why the uploads check exists.
const uploadsHint = "large uploads from other `container` VMs to NodePort and LoadBalancer Services stall; see docs/reference/failure-modes.md#vmnet-tso-super-frames"

// verifyUploads checks what keeps large uploads from other `container` VMs
// working. vmnet hands a node such senders' TSO super-frames unsegmented;
// the kernel's IP forwarding drops them, so nothing may forward them with
// it. On Cilium clusters, eBPF host routing hands them to the pod instead
// (bpf.masquerade=true, see internal/cni). Cilium falls back to legacy
// host routing, through ip_forward, when the kernel lacks something, so
// verify reads the mode each agent actually runs.
func (m *Manager) verifyUploads(ctx context.Context, r *Report, c *state.Cluster, d distro.Distro, pods []kubeObject) {
	if c.CNI != "cilium" {
		r.add("uploads", CheckSkip, "flannel clusters: not handled yet", "")
		return
	}
	cp := c.ControlPlanes()[0]
	var agents []kubeObject
	for _, p := range pods {
		if p.Metadata.Namespace == "kube-system" && p.Metadata.Labels["k8s-app"] == "cilium" && p.Status.Phase == "Running" {
			agents = append(agents, p)
		}
	}
	if len(agents) == 0 {
		r.add("uploads", CheckWarn, "no running Cilium agent to ask", uploadsHint)
		return
	}
	var legacy []string
	for _, p := range agents {
		out, err := m.Container.Exec(ctx, cp.Name, d.Kubectl("-n", "kube-system", "exec", p.Metadata.Name,
			"-c", "cilium-agent", "--", "cilium-dbg", "status", "-o", "json")...)
		if err != nil {
			legacy = append(legacy, fmt.Sprintf("%s: %s", p.Spec.NodeName, lastLine(err)))
			continue
		}
		if mode := hostRouting(out); mode != "BPF" {
			legacy = append(legacy, fmt.Sprintf("%s: host routing %q", p.Spec.NodeName, mode))
		}
	}
	sort.Strings(legacy)
	if len(legacy) > 0 {
		r.add("uploads", CheckWarn, strings.Join(legacy, "; "), uploadsHint)
		return
	}
	r.add("uploads", CheckPass, fmt.Sprintf("Cilium eBPF host routing on %d nodes", len(agents)), "")
}

// hostRouting returns the intra-host routing mode from `cilium-dbg status -o
// json`: "BPF" or "Legacy".
func hostRouting(status []byte) string {
	var s struct {
		Routing struct {
			Mode string `json:"intra-host-routing-mode"`
		} `json:"routing"`
	}
	if json.Unmarshal(status, &s) != nil || s.Routing.Mode == "" {
		return "unknown"
	}
	return s.Routing.Mode
}
