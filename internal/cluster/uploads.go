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
// it.
//
// On Cilium clusters, eBPF host routing hands them to the pod instead
// (bpf.masquerade=true, see internal/cni). Cilium falls back to legacy
// host routing, through ip_forward, when the kernel lacks something, so
// verify reads the mode each agent actually runs.
//
// On flannel clusters, kona-edge-proxy on each node (images/node/edge-proxy)
// takes those connections and opens new ones from the node.
func (m *Manager) verifyUploads(ctx context.Context, r *Report, c *state.Cluster, d distro.Distro, pods []kubeObject, running map[string]bool) {
	if c.CNI != "cilium" {
		m.verifyEdgeProxy(ctx, r, c, running)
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

// edgeProxyProbe prints one word about a node's edge proxy: "old" when the
// node image predates it, "down" when it isn't running, "unhooked" when
// PREROUTING doesn't jump to its chain, else "ok".
const edgeProxyProbe = `test -x /usr/local/bin/kona-edge-proxy || { echo old; exit; }
pgrep -x kona-edge-proxy >/dev/null || { echo down; exit; }
iptables -w -t nat -C PREROUTING -i eth0 -p tcp -j KONA-EDGE 2>/dev/null || { echo unhooked; exit; }
echo ok`

func (m *Manager) verifyEdgeProxy(ctx context.Context, r *Report, c *state.Cluster, running map[string]bool) {
	var old, bad []string
	ok := 0
	for _, n := range c.Nodes {
		if !running[n.Name] {
			continue
		}
		out, err := m.Container.Exec(ctx, n.Name, "sh", "-c", edgeProxyProbe)
		switch got := strings.TrimSpace(string(out)); {
		case err != nil:
			bad = append(bad, n.Name+": "+lastLine(err))
		case got == "ok":
			ok++
		case got == "old":
			old = append(old, n.Name)
		case got == "down":
			bad = append(bad, n.Name+": kona-edge-proxy is not running")
		case got == "unhooked":
			bad = append(bad, n.Name+": PREROUTING doesn't jump to KONA-EDGE")
		default:
			bad = append(bad, fmt.Sprintf("%s: unexpected probe output %q", n.Name, got))
		}
	}
	switch {
	case len(bad) > 0:
		r.add("uploads", CheckWarn, strings.Join(bad, "; "),
			"see `kona ssh <node> -- journalctl -u kona-edge-proxy` (kubeadm) or /var/log/kona-edge-proxy.log (k3s)")
	case len(old) > 0 && ok == 0:
		r.add("uploads", CheckSkip, "node image predates kona-edge-proxy (cluster made by an older kona)", uploadsHint)
	case len(old) > 0:
		r.add("uploads", CheckWarn, "no kona-edge-proxy in the node image of: "+strings.Join(old, ", "), uploadsHint)
	case ok == 0:
		r.add("uploads", CheckSkip, "no running node", "")
	default:
		r.add("uploads", CheckPass, fmt.Sprintf("kona-edge-proxy on %d nodes", ok), "")
	}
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
