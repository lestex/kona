package addon

import (
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

// The manifests name image versions; versions.env is what `kona version`
// prints. They must agree.
func TestImagesMatchVersionsEnv(t *testing.T) {
	env, err := os.ReadFile("../../versions.env")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		manifest   []byte
		image, pin string
	}{
		{localPath, "docker.io/rancher/local-path-provisioner", "LOCAL_PATH_VERSION"},
		{metricsServer, "registry.k8s.io/metrics-server/metrics-server", "METRICS_SERVER_VERSION"},
		{metalLB, "quay.io/metallb/controller", "METALLB_VERSION"},
		{metalLB, "quay.io/metallb/speaker", "METALLB_VERSION"},
	} {
		v := regexp.MustCompile(`(?m)^` + tc.pin + `=(.+)$`).FindSubmatch(env)
		if v == nil {
			t.Fatalf("no %s in versions.env", tc.pin)
		}
		if want := tc.image + ":" + string(v[1]); !strings.Contains(string(tc.manifest), want) {
			t.Errorf("manifest doesn't use %s", want)
		}
	}
}

func TestApplyCommandRoundTrips(t *testing.T) {
	want := strings.Repeat("a: 'quoted' \"$HOME\"\n", 10000)
	cmd, err := ApplyCommand([]string{"sh", "-c", "cat", "--"}, []byte(want))
	if err != nil {
		t.Fatal(err)
	}
	// "sh -c cat -- apply -f -" prints its stdin: the decoded manifest.
	out, err := exec.Command(cmd[0], cmd[1:]...).Output()
	if err != nil || string(out) != want {
		t.Fatalf("got %d bytes, want %d (%v)", len(out), len(want), err)
	}
}

// kona's two changes to MetalLB's manifest, easy to lose in a version bump.
func TestMetalLBKeepsKonaChanges(t *testing.T) {
	if n := strings.Count(string(metalLB), "# kona: added"); n != 2 {
		t.Errorf("%d changes marked in metallb.yaml, want 2", n)
	}
}
