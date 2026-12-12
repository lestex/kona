package cluster

import (
	"context"
	"strings"
	"testing"

	"github.com/lestex/kona/internal/execx"
)

func TestCreateInstallsAddonsOnKubeadmOnly(t *testing.T) {
	for distro, want := range map[string]bool{"k3s": false, "kubeadm": true} {
		m, _, log, o := setup(t)
		inner := captureRunner(m)
		o.Distro = distro
		if err := m.Create(context.Background(), o); err != nil {
			t.Fatalf("%s: %v\n%s", distro, err, log)
		}
		if got := strings.Contains(strings.Join(inner.Calls, "\n"), "gunzip | kubectl"); got != want {
			t.Errorf("%s: add-ons applied = %v, want %v", distro, got, want)
		}
		if c := mustLoad(t, m, "kona"); len(c.Addons) == 0 {
			t.Errorf("%s: add-ons not recorded in state", distro)
		}
	}
}

func TestVerifyStorage(t *testing.T) {
	noDefault := strings.Replace(storageClassObj, `"true"`, `"false"`, 1)
	for name, tc := range map[string]struct {
		addons   []string
		oldState bool
		want     string
	}{
		"healthy":                {[]string{storageClassObj, deploymentObj("local-path-provisioner", 1)}, false, CheckPass},
		"not ready":              {[]string{storageClassObj, deploymentObj("local-path-provisioner", 0)}, false, CheckFail},
		"no default class":       {[]string{noDefault, deploymentObj("local-path-provisioner", 1)}, false, CheckWarn},
		"missing":                {nil, false, CheckFail},
		"older cluster without":  {nil, true, CheckSkip},
		"older cluster that has": {[]string{storageClassObj, deploymentObj("local-path-provisioner", 1)}, true, CheckPass},
	} {
		t.Run(name, func(t *testing.T) {
			m, s := verifySetup(t)
			s.addons = tc.addons
			if tc.oldState {
				forgetAddons(t, m)
			}
			if got := checks(t, m)["storage"]; got.Status != tc.want {
				t.Errorf("storage = %s (%s), want %s", got.Status, got.Detail, tc.want)
			}
		})
	}
}

func TestVerifyMetrics(t *testing.T) {
	for name, tc := range map[string]struct {
		addons   []string
		oldState bool
		want     string
	}{
		"healthy":               {[]string{metricsObj("True")}, false, CheckPass},
		"unavailable":           {[]string{metricsObj("False")}, false, CheckFail},
		"missing":               {nil, false, CheckFail},
		"older cluster without": {nil, true, CheckSkip},
	} {
		t.Run(name, func(t *testing.T) {
			m, s := verifySetup(t)
			s.addons = tc.addons
			if tc.oldState {
				forgetAddons(t, m)
			}
			if got := checks(t, m)["metrics"]; got.Status != tc.want {
				t.Errorf("metrics = %s (%s), want %s", got.Status, got.Detail, tc.want)
			}
		})
	}
}

func TestVerifyLoadBalancer(t *testing.T) {
	svc := func(spec, ingress string) string {
		return `{"kind":"Service","metadata":{"name":"web","namespace":"default"},"spec":{"type":"LoadBalancer"` + spec +
			`},"status":{"loadBalancer":{"ingress":[` + ingress + `]}}}`
	}
	for name, tc := range map[string]struct {
		distro   string
		addons   []string
		oldState bool
		want     string
	}{
		"kubeadm healthy":         {"kubeadm", []string{metalLBObj(1), svc("", `{"ip":"192.168.70.210"}`)}, false, CheckPass},
		"kubeadm not ready":       {"kubeadm", []string{metalLBObj(0)}, false, CheckFail},
		"kubeadm missing":         {"kubeadm", nil, false, CheckFail},
		"older kubeadm without":   {"kubeadm", nil, true, CheckSkip},
		"k3s has no controller":   {"k3s", nil, false, CheckPass},
		"service without address": {"k3s", []string{svc("", "")}, false, CheckWarn},
		"someone else's class":    {"k3s", []string{svc(`,"loadBalancerClass":"other"`, "")}, false, CheckPass},
	} {
		t.Run(name, func(t *testing.T) {
			m, s := verifySetup(t)
			s.addons = tc.addons
			c := mustLoad(t, m, "kona")
			c.Distro = tc.distro
			if err := m.Store.Save(c); err != nil {
				t.Fatal(err)
			}
			if tc.oldState {
				forgetAddons(t, m)
			}
			if got := checks(t, m)["loadbalancer"]; got.Status != tc.want {
				t.Errorf("loadbalancer = %s (%s), want %s", got.Status, got.Detail, tc.want)
			}
		})
	}
}

// MetalLB's webhook refuses the address pool until the controller is up.
func TestCreateRetriesLoadBalancerPool(t *testing.T) {
	m, s, log, o := setup(t)
	o.Distro = "kubeadm"
	s.failApply = 3
	if err := m.Create(context.Background(), o); err != nil {
		t.Fatalf("Create: %v\n%s", err, log)
	}
	if s.failApply != 0 || !strings.Contains(log.String(), "192.168.70.210-192.168.70.239") {
		t.Fatalf("%d failures left:\n%s", s.failApply, log)
	}
	s.failApply = 1 << 30
	o.Name = "other"
	if err := m.Create(context.Background(), o); err == nil || !strings.Contains(err.Error(), "failed calling webhook") {
		t.Fatalf("want the webhook error, got %v", err)
	}
}

// forgetAddons makes the cluster look like an older kona created it.
func forgetAddons(t *testing.T, m *Manager) {
	t.Helper()
	c := mustLoad(t, m, "kona")
	c.Addons = nil
	if err := m.Store.Save(c); err != nil {
		t.Fatal(err)
	}
}

func captureRunner(m *Manager) *execx.Fake { return m.Container.Runner.(*execx.Fake) }
