// Package cni installs non-default CNIs. Cilium is installed from the host
// with the pinned Cilium CLI (Helm mode) against the cluster kubeconfig.
package cni

import (
	"strings"

	"github.com/lestex/kona/internal/state"
	"github.com/lestex/kona/internal/version"
)

// CiliumVersion is the pinned Cilium release without the leading "v".
func CiliumVersion() string { return strings.TrimPrefix(version.Get("CILIUM_VERSION"), "v") }

// CiliumInstallArgs returns `cilium install` arguments for c.
//
// Datapath: kube-proxy replacement with VXLAN tunneling, which keeps pod
// routing independent of the underlay (docs/design/networking.md).
// The API server is addressed directly (k8sServiceHost) because there is
// no kube-proxy to program the kubernetes Service.
//
// bpf.masquerade=true turns on eBPF host routing, which Cilium only uses
// with eBPF masquerading. It hands NodePort and LoadBalancer traffic to
// the pod without the kernel's IP forwarding. That matters on vmnet:
// another `container` VM's TCP arrives as unsegmented TSO super-frames,
// which ip_forward drops, so large uploads from such VMs stall under
// legacy host routing (docs/reference/failure-modes.md).
//
// CNI paths stay at Cilium's defaults for both distros: with
// --flannel-backend=none k3s leaves containerd on /etc/cni/net.d and
// /opt/cni/bin (its own data-dir paths apply only in flannel mode).
func CiliumInstallArgs(c *state.Cluster, kubeconfig, context string) []string {
	cp := c.ControlPlanes()[0]
	return []string{"install",
		"--kubeconfig", kubeconfig, "--context", context,
		"--version", CiliumVersion(),
		"--set", "kubeProxyReplacement=true",
		"--set", "k8sServiceHost=" + cp.IP,
		"--set", "k8sServicePort=6443",
		"--set", "routingMode=tunnel",
		"--set", "tunnelProtocol=vxlan",
		"--set", "bpf.masquerade=true",
		"--set", "ipam.mode=kubernetes",
		"--set", "operator.replicas=1",
		"--set", "hubble.enabled=true",
		"--set", "hubble.relay.enabled=true",
	}
}

// CiliumKernelRequires lists the kernel features Cilium needs, as installed
// by CiliumInstallArgs, beyond what every node checks at boot (VXLAN among
// them): the ingress/clsact qdisc its BPF programs attach to (a Cilium
// system requirement). Nodes get them as KONA_REQUIRE and check them at
// boot (images/node/kona-node), so a kernel without them fails there with
// the CONFIG_ name rather than as a broken datapath later. Switching to
// tunnelProtocol=geneve would add CONFIG_GENEVE here.
func CiliumKernelRequires() []string { return []string{"CONFIG_NET_SCH_INGRESS"} }

// CiliumStatusArgs waits until Cilium reports healthy.
func CiliumStatusArgs(kubeconfig, context, wait string) []string {
	return []string{"status", "--kubeconfig", kubeconfig, "--context", context, "--wait", "--wait-duration", wait}
}
