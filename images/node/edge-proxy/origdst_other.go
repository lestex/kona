//go:build !linux

package main

import (
	"errors"
	"net"
)

// originalDst needs Linux's SO_ORIGINAL_DST; the proxy only runs on nodes.
func originalDst(*net.TCPConn) (string, error) {
	return "", errors.New("SO_ORIGINAL_DST is Linux-only")
}
