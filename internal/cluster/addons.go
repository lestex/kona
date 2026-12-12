package cluster

import (
	"context"
	"fmt"
	"net/netip"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/lestex/kona/internal/addon"
	"github.com/lestex/kona/internal/distro"
	"github.com/lestex/kona/internal/netplan"
	"github.com/lestex/kona/internal/state"
)

// installAddons applies the cluster's add-ons on distros that don't bundle
// them. Applying is idempotent, so a resumed create repeats it.
func (m *Manager) installAddons(ctx context.Context, d distro.Distro, c *state.Cluster) error {
	if d.BundlesAddons() {
		return nil
	}
	for _, a := range addon.All() {
		if !slices.Contains(c.Addons, a.ID) {
			continue // resuming a cluster planned by an older kona
		}
		m.logf("• Installing %s (%s)", a.Name, a.ID)
		if err := m.apply(ctx, d, c, a.Manifest); err != nil {
			return fmt.Errorf("install %s: %w", a.Name, err)
		}
	}
	return nil
}

// configureLoadBalancer gives MetalLB the cluster's Service addresses. Its
// webhook must be up to accept them, so this retries until deadline.
func (m *Manager) configureLoadBalancer(ctx context.Context, d distro.Distro, c *state.Cluster, deadline time.Time) error {
	if d.BundlesAddons() || !slices.Contains(c.Addons, addon.LoadBalancer) {
		return nil
	}
	subnet, err := netip.ParsePrefix(c.Network.Subnet)
	if err != nil {
		return err
	}
	first, last := netplan.ServicePool(subnet)
	m.logf("• Configuring LoadBalancer Services on %s-%s", first, last)
	for {
		err := m.apply(ctx, d, c, addon.LoadBalancerPool(first.String(), last.String()))
		if err == nil {
			return nil
		}
		if !m.Now().Before(deadline) {
			return fmt.Errorf("configure MetalLB before --wait expired (see `kubectl -n metallb-system get pods`): %w", err)
		}
		if err := m.Sleep(ctx, pollInterval); err != nil {
			return err
		}
	}
}

// apply runs `kubectl apply` with manifest on the first control plane.
func (m *Manager) apply(ctx context.Context, d distro.Distro, c *state.Cluster, manifest []byte) error {
	cmd, err := addon.ApplyCommand(d.Kubectl(), manifest)
	if err != nil {
		return err
	}
	_, err = m.Container.Exec(ctx, c.ControlPlanes()[0].Name, cmd...)
	return err
}

// defaultClassAnnotation marks the StorageClass of PVCs that name none.
const defaultClassAnnotation = "storageclass.kubernetes.io/is-default-class"

func verifyAddons(r *Report, c *state.Cluster, d distro.Distro, byKind map[string][]kubeObject) {
	verifyStorage(r, c, byKind)
	verifyMetrics(r, c, byKind)
	verifyLoadBalancer(r, c, d, byKind)
}

// missingAddon reports an add-on that isn't there: a failure if the cluster
// was created with it, and nothing to check if an older kona made the
// cluster without it.
func missingAddon(r *Report, c *state.Cluster, id, detail string) {
	if slices.Contains(c.Addons, id) {
		r.add(id, CheckFail, detail, "recreate the cluster, or reinstall the add-on")
		return
	}
	r.add(id, CheckSkip, "not installed (cluster made by an older kona)", "")
}

func verifyStorage(r *Report, c *state.Cluster, byKind map[string][]kubeObject) {
	dep, ok := findObject(byKind["Deployment"], "kube-system", "local-path-provisioner")
	if !ok {
		missingAddon(r, c, addon.Storage, "no kube-system/local-path-provisioner Deployment")
		return
	}
	if dep.Status.ReadyReplicas < 1 {
		r.add(addon.Storage, CheckFail, "local-path-provisioner has no ready replica",
			"see `kubectl -n kube-system logs deploy/local-path-provisioner`")
		return
	}
	var defaults []string
	for _, sc := range byKind["StorageClass"] {
		if sc.Metadata.Annotations[defaultClassAnnotation] == "true" {
			defaults = append(defaults, sc.Metadata.Name)
		}
	}
	sort.Strings(defaults)
	if len(defaults) == 0 {
		// Can be deliberate, so it doesn't fail `start`.
		r.add(addon.Storage, CheckWarn, "no default StorageClass: PVCs must name one", "see `kubectl get storageclass`")
		return
	}
	r.add(addon.Storage, CheckPass, "default StorageClass "+strings.Join(defaults, ", "), "")
}

// metricsAPI is what `kubectl top` and the HorizontalPodAutoscaler read. Its
// Available condition means the API server got an answer from metrics-server.
const metricsAPI = "v1beta1.metrics.k8s.io"

func verifyMetrics(r *Report, c *state.Cluster, byKind map[string][]kubeObject) {
	api, ok := findObject(byKind["APIService"], "", metricsAPI)
	switch {
	case !ok:
		missingAddon(r, c, addon.Metrics, "no "+metricsAPI+" APIService")
	case !conditionTrue(api, "Available"):
		r.add(addon.Metrics, CheckFail, "the metrics API is not available",
			"see `kubectl describe apiservice "+metricsAPI+"`")
	default:
		r.add(addon.Metrics, CheckPass, "metrics API available (kubectl top)", "")
	}
}

// verifyLoadBalancer checks what assigns addresses to LoadBalancer Services:
// MetalLB on kubeadm; on k3s its ServiceLB, which runs inside k3s itself. The
// speakers and ServiceLB's per-Service pods are DaemonSets, checked as such.
func verifyLoadBalancer(r *Report, c *state.Cluster, d distro.Distro, byKind map[string][]kubeObject) {
	name := "ServiceLB (part of k3s)"
	if !d.BundlesAddons() {
		name = "MetalLB"
		dep, ok := findObject(byKind["Deployment"], "metallb-system", "controller")
		if !ok {
			missingAddon(r, c, addon.LoadBalancer, "no metallb-system/controller Deployment")
			return
		}
		if dep.Status.ReadyReplicas < 1 {
			r.add(addon.LoadBalancer, CheckFail, "the MetalLB controller has no ready replica",
				"see `kubectl -n metallb-system logs deploy/controller`")
			return
		}
	}
	served := 0
	var pending []string
	for _, s := range byKind["Service"] {
		if s.Spec.Type != "LoadBalancer" || s.Spec.LoadBalancerClass != "" {
			continue
		}
		if len(s.Status.LoadBalancer.Ingress) == 0 {
			pending = append(pending, s.Metadata.Namespace+"/"+s.Metadata.Name)
			continue
		}
		served++
	}
	if len(pending) > 0 {
		// Often the Service's own problem (a port in use), so no failure.
		sort.Strings(pending)
		r.add(addon.LoadBalancer, CheckWarn, "no address yet: "+strings.Join(pending, ", "), "see `kubectl -n <namespace> describe service <name>`")
		return
	}
	r.add(addon.LoadBalancer, CheckPass, fmt.Sprintf("%s, %d Service(s) with an address", name, served), "")
}

func findObject(objs []kubeObject, namespace, name string) (kubeObject, bool) {
	for _, o := range objs {
		if o.Metadata.Namespace == namespace && o.Metadata.Name == name {
			return o, true
		}
	}
	return kubeObject{}, false
}
