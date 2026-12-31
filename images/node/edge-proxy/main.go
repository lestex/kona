// Command kona-edge-proxy keeps large uploads from other `container` VMs
// working on flannel nodes.
//
// vmnet hands a node such a VM's TCP as TSO super-frames without GSO
// metadata. Local delivery accepts them, but IP forwarding drops them, so an
// upload to a NodePort or LoadBalancer Service, which kube-proxy forwards to
// a pod, stalls (docs/reference/failure-modes.md#vmnet-tso-super-frames).
//
// The proxy redirects that traffic to itself, where it is delivered locally,
// and opens a new connection to the original destination from the node. The
// node's own TCP stack segments that one, and kube-proxy routes it as usual.
// Only TCP that arrives on eth0 from anything but the gateway (the Mac) is
// redirected: the Mac segments correctly and keeps its source address.
package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	log.SetFlags(0)
	var cfg config
	flag.IntVar(&cfg.port, "port", 15080, "port the redirected connections arrive on")
	flag.StringVar(&cfg.iface, "iface", "eth0", "interface the uploads arrive on")
	flag.StringVar(&cfg.nodePorts, "nodeport-range", "30000:32767", "NodePort range")
	flag.StringVar(&cfg.kubectl, "kubectl", "kubectl", "kubectl binary")
	flag.StringVar(&cfg.kubeconfig, "kubeconfig", "", "the node's kubelet kubeconfig, used to watch Services")
	flag.IntVar(&cfg.backendMSS, "backend-mss", 1200, "TCP MSS of the connections the proxy opens; 0 leaves it to the kernel")
	flag.Parse()
	if cfg.kubeconfig == "" {
		log.Fatal("--kubeconfig is required")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, cfg); err != nil {
		log.Fatal(err)
	}
}
