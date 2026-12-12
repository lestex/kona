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
				c := mustLoad(t, m, "kona")
				c.Addons = nil
				if err := m.Store.Save(c); err != nil {
					t.Fatal(err)
				}
			}
			if got := checks(t, m)["storage"]; got.Status != tc.want {
				t.Errorf("storage = %s (%s), want %s", got.Status, got.Detail, tc.want)
			}
		})
	}
}

func captureRunner(m *Manager) *execx.Fake { return m.Container.Runner.(*execx.Fake) }
