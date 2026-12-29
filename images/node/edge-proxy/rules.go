package main

import (
	"fmt"
	"net/netip"
	"os/exec"
	"slices"
	"strings"
)

// chain is the nat chain the proxy owns. PREROUTING jumps to it first, for
// TCP arriving on the uplink.
const chain = "KONA-EDGE"

// ruleSet is what gets redirected to the proxy.
type ruleSet struct {
	port          int
	gateway       netip.Addr
	nodePorts     string   // "30000:32767"
	loadBalancers []string // "192.168.70.210:80", sorted
}

// lines returns the chain's rules as `iptables -S` prints them.
func (r ruleSet) lines() []string {
	to := fmt.Sprintf("-j REDIRECT --to-ports %d", r.port)
	out := []string{
		fmt.Sprintf("-A %s -s %s/32 -j RETURN", chain, r.gateway),
		fmt.Sprintf("-A %s -p tcp -m addrtype --dst-type LOCAL -m tcp --dport %s %s", chain, r.nodePorts, to),
	}
	for _, lb := range r.loadBalancers {
		ap, err := netip.ParseAddrPort(lb)
		if err != nil || !ap.Addr().Is4() {
			continue
		}
		out = append(out, fmt.Sprintf("-A %s -d %s/32 -p tcp -m tcp --dport %d %s", chain, ap.Addr(), ap.Port(), to))
	}
	return out
}

// restore is the iptables-restore input that replaces the chain: with
// --noflush, declaring a chain flushes only that chain, atomically.
func (r ruleSet) restore() string {
	return "*nat\n:" + chain + " - [0:0]\n" + strings.Join(r.lines(), "\n") + "\nCOMMIT\n"
}

// jump is PREROUTING's rule into the chain.
func jump(iface string) string {
	return fmt.Sprintf("-A PREROUTING -i %s -p tcp -j %s", iface, chain)
}

// hookFirst reports whether PREROUTING's first rule is the jump, given
// `iptables -t nat -S PREROUTING`.
func hookFirst(prerouting, iface string) bool {
	for _, l := range strings.Split(prerouting, "\n") {
		if strings.HasPrefix(l, "-A ") {
			return l == jump(iface)
		}
	}
	return false
}

// chainMatches reports whether `iptables -t nat -S KONA-EDGE` shows r.
func chainMatches(listing string, r ruleSet) bool {
	var have []string
	for _, l := range strings.Split(listing, "\n") {
		if strings.HasPrefix(l, "-A ") {
			have = append(have, l)
		}
	}
	return slices.Equal(have, r.lines())
}

type iptables struct{}

func (iptables) run(args ...string) (string, error) {
	out, err := exec.Command("iptables", append([]string{"-w", "-t", "nat"}, args...)...).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("iptables %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

// sync makes the chain hold r and PREROUTING jump to it first.
func (t iptables) sync(r ruleSet, iface string) error {
	if listing, err := t.run("-S", chain); err != nil || !chainMatches(listing, r) {
		cmd := exec.Command("iptables-restore", "-w", "--noflush")
		cmd.Stdin = strings.NewReader(r.restore())
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("iptables-restore: %v: %s", err, strings.TrimSpace(string(out)))
		}
	}
	pre, err := t.run("-S", "PREROUTING")
	if err != nil {
		return err
	}
	if hookFirst(pre, iface) {
		return nil
	}
	rule := strings.Fields(strings.TrimPrefix(jump(iface), "-A PREROUTING "))
	for t.delete(rule) == nil {
	}
	_, err = t.run(append([]string{"-I", "PREROUTING", "1"}, rule...)...)
	return err
}

func (t iptables) delete(rule []string) error {
	_, err := t.run(append([]string{"-D", "PREROUTING"}, rule...)...)
	return err
}

// remove takes the jump and the chain out, so NodePorts work without the
// proxy.
func (t iptables) remove(iface string) error {
	for t.delete(strings.Fields(strings.TrimPrefix(jump(iface), "-A PREROUTING "))) == nil {
	}
	if _, err := t.run("-F", chain); err != nil {
		return err
	}
	_, err := t.run("-X", chain)
	return err
}
