// Package addon holds the cluster add-ons every kona cluster has: what k3s
// bundles, and what kona installs on distros that don't (kubeadm).
package addon

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/base64"
	"fmt"
	"strings"
)

// Add-on IDs, as stored in the cluster state and shown by `kona verify
// cluster`.
const (
	Storage      = "storage"
	Metrics      = "metrics"
	LoadBalancer = "loadbalancer"
)

// Addon is one add-on and the manifest that installs it.
type Addon struct {
	ID string
	// Name is the component, for messages.
	Name     string
	Manifest []byte
}

//go:embed manifests/local-path.yaml
var localPath []byte

//go:embed manifests/metrics-server.yaml
var metricsServer []byte

//go:embed manifests/metallb.yaml
var metalLB []byte

// All returns every add-on in install order.
func All() []Addon {
	return []Addon{
		{ID: Storage, Name: "local-path-provisioner", Manifest: localPath},
		{ID: Metrics, Name: "metrics-server", Manifest: metricsServer},
		{ID: LoadBalancer, Name: "MetalLB", Manifest: metalLB},
	}
}

// IDs returns the IDs of All.
func IDs() []string {
	var ids []string
	for _, a := range All() {
		ids = append(ids, a.ID)
	}
	return ids
}

// LoadBalancerPool returns the MetalLB configuration that hands out first to
// last, answering ARP for them on the cluster's network (L2 mode). MetalLB's
// webhook checks it, so it only applies once the controller is up.
func LoadBalancerPool(first, last string) []byte {
	return fmt.Appendf(nil, `apiVersion: metallb.io/v1beta1
kind: IPAddressPool
metadata:
  name: kona
  namespace: metallb-system
spec:
  addresses: ["%s-%s"]
---
apiVersion: metallb.io/v1beta1
kind: L2Advertisement
metadata:
  name: kona
  namespace: metallb-system
spec:
  ipAddressPools: [kona]
`, first, last)
}

// ApplyCommand returns a node command that pipes manifest into kubectl, the
// command prefix that runs kubectl as admin there. The manifest travels
// gzipped in the argument: Linux limits one argument to 128 KiB.
func ApplyCommand(kubectl []string, manifest []byte) ([]string, error) {
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	if _, err := z.Write(manifest); err != nil {
		return nil, err
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	return []string{"bash", "-c", fmt.Sprintf("set -o pipefail; echo %s | base64 -d | gunzip | %s apply -f -",
		base64.StdEncoding.EncodeToString(b.Bytes()), strings.Join(kubectl, " "))}, nil
}
