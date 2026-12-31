package main

import (
	"io"
	"net"
	"net/netip"
	"slices"
	"strings"
	"testing"
)

func TestDefaultGateway(t *testing.T) {
	route := "Iface\tDestination\tGateway \tFlags\tRefCnt\tUse\tMetric\tMask\t\tMTU\tWindow\tIRTT\n" +
		"eth0\t0047A8C0\t00000000\t0001\t0\t0\t0\t00FFFFFF\t0\t0\t0\n" +
		"eth0\t00000000\t0147A8C0\t0003\t0\t0\t0\t00000000\t0\t0\t0\n"
	gw, err := defaultGateway(route, "eth0")
	if err != nil || gw != netip.MustParseAddr("192.168.71.1") {
		t.Fatalf("gateway = %v, %v", gw, err)
	}
	if _, err := defaultGateway(route, "eth1"); err == nil {
		t.Fatal("found a gateway on eth1")
	}
}

func testRules() ruleSet {
	return ruleSet{port: 15080, gateway: netip.MustParseAddr("192.168.71.1"), nodePorts: "30000:32767",
		loadBalancers: []string{"192.168.71.210:80", "192.168.71.211:443", "[fd00::1]:80", "bogus"}}
}

func TestRuleLines(t *testing.T) {
	want := []string{
		"-A KONA-EDGE -s 192.168.71.1/32 -j RETURN",
		"-A KONA-EDGE -p tcp -m addrtype --dst-type LOCAL -m tcp --dport 30000:32767 -j REDIRECT --to-ports 15080",
		"-A KONA-EDGE -d 192.168.71.210/32 -p tcp -m tcp --dport 80 -j REDIRECT --to-ports 15080",
		"-A KONA-EDGE -d 192.168.71.211/32 -p tcp -m tcp --dport 443 -j REDIRECT --to-ports 15080",
	}
	if got := testRules().lines(); !slices.Equal(got, want) {
		t.Fatalf("lines:\n%s", strings.Join(got, "\n"))
	}
	r := testRules().restore()
	if !strings.HasPrefix(r, "*nat\n:KONA-EDGE - [0:0]\n-A KONA-EDGE -s") || !strings.HasSuffix(r, "\nCOMMIT\n") {
		t.Fatalf("restore:\n%s", r)
	}
}

func TestChainMatches(t *testing.T) {
	r := testRules()
	listing := "-N KONA-EDGE\n" + strings.Join(r.lines(), "\n") + "\n"
	if !chainMatches(listing, r) {
		t.Fatal("identical chain reported as different")
	}
	r.loadBalancers = r.loadBalancers[:1]
	if chainMatches(listing, r) {
		t.Fatal("chain with an extra rule reported as matching")
	}
}

func TestHookFirst(t *testing.T) {
	ours := "-P PREROUTING ACCEPT\n-A PREROUTING -i eth0 -p tcp -j KONA-EDGE\n-A PREROUTING -j KUBE-SERVICES\n"
	if !hookFirst(ours, "eth0") {
		t.Fatal("jump first not recognised")
	}
	moved := "-P PREROUTING ACCEPT\n-A PREROUTING -j KUBE-SERVICES\n-A PREROUTING -i eth0 -p tcp -j KONA-EDGE\n"
	if hookFirst(moved, "eth0") || hookFirst("-P PREROUTING ACCEPT\n", "eth0") {
		t.Fatal("jump reported first when it isn't")
	}
}

// The watch stream as kubectl prints it: indented JSON objects, one per
// event.
const watchStream = `{
    "type": "ADDED",
    "object": {"metadata": {"namespace": "default", "name": "web"},
        "spec": {"type": "LoadBalancer", "ports": [{"port": 80, "protocol": "TCP"}, {"port": 53, "protocol": "UDP"}]},
        "status": {"loadBalancer": {}}}
}
{
    "type": "ADDED",
    "object": {"metadata": {"namespace": "default", "name": "np"},
        "spec": {"type": "NodePort", "ports": [{"port": 8080}]}}
}
{
    "type": "MODIFIED",
    "object": {"metadata": {"namespace": "default", "name": "web"},
        "spec": {"type": "LoadBalancer", "ports": [{"port": 80, "protocol": "TCP"}, {"port": 53, "protocol": "UDP"}]},
        "status": {"loadBalancer": {"ingress": [{"ip": "192.168.71.10"}, {"ip": "192.168.71.20"}, {"ip": "fd00::1"}]}}}
}
{
    "type": "DELETED",
    "object": {"metadata": {"namespace": "default", "name": "web"}, "spec": {"type": "LoadBalancer"}}
}
`

func TestFollow(t *testing.T) {
	var seen [][]string
	if err := follow(strings.NewReader(watchStream), func(a []string) { seen = append(seen, a) }); err != nil {
		t.Fatal(err)
	}
	// Only changes are applied: the address-less ADDED and the NodePort
	// change nothing.
	if len(seen) != 2 || !slices.Equal(seen[0], []string{"192.168.71.10:80", "192.168.71.20:80"}) || len(seen[1]) != 0 {
		t.Fatalf("applied: %q", seen)
	}
	if err := follow(strings.NewReader(`{"type": `), func([]string) {}); err == nil {
		t.Fatal("truncated stream accepted")
	}
}

// pipe passes a finished upload on as a half-close and still returns the
// response, as an HTTP POST through the proxy needs.
func TestPipeHalfClose(t *testing.T) {
	server, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	go func() {
		c, err := server.Accept()
		if err != nil {
			return
		}
		n, _ := io.Copy(io.Discard, c)
		c.Write([]byte(strings.Repeat("x", int(n%7)+1)))
		c.Close()
	}()
	front, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer front.Close()
	go func() {
		c, err := front.Accept()
		if err != nil {
			return
		}
		b, err := net.Dial("tcp4", server.Addr().String())
		if err != nil {
			return
		}
		pipe(c.(*net.TCPConn), b.(*net.TCPConn))
		c.Close()
		b.Close()
	}()
	c, err := net.Dial("tcp4", front.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := c.Write(make([]byte, 1<<20)); err != nil {
		t.Fatal(err)
	}
	c.(*net.TCPConn).CloseWrite()
	got, err := io.ReadAll(c)
	if err != nil || string(got) != strings.Repeat("x", (1<<20)%7+1) {
		t.Fatalf("response %q, %v", got, err)
	}
}
