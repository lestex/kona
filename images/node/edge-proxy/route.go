package main

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net/netip"
	"strings"
)

// defaultGateway returns iface's default gateway from /proc/net/route,
// where addresses are hex in host byte order.
func defaultGateway(route, iface string) (netip.Addr, error) {
	for _, line := range strings.Split(route, "\n")[1:] {
		f := strings.Fields(line)
		if len(f) < 3 || f[0] != iface || f[1] != "00000000" {
			continue
		}
		b, err := hex.DecodeString(f[2])
		if err != nil || len(b) != 4 {
			return netip.Addr{}, fmt.Errorf("bad gateway %q in /proc/net/route", f[2])
		}
		var a [4]byte
		binary.BigEndian.PutUint32(a[:], binary.LittleEndian.Uint32(b))
		return netip.AddrFrom4(a), nil
	}
	return netip.Addr{}, fmt.Errorf("no default route via %s", iface)
}
