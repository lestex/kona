package main

import (
	"context"
	"errors"
	"io"
	"log"
	"net"
	"syscall"
	"time"
)

// serve accepts redirected connections until ln is closed.
func serve(ctx context.Context, ln net.Listener, mss int) error {
	for {
		c, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return nil
			}
			log.Printf("accept: %v", err)
			time.Sleep(100 * time.Millisecond)
			continue
		}
		go handle(c.(*net.TCPConn), mss)
	}
}

// handle connects to the connection's original destination from the node
// and copies both ways. kube-proxy's OUTPUT rules route the new
// connection to an endpoint, like any connection the node opens.
//
// The new connection's MSS is clamped. Its destination is one of the
// node's own addresses (a NodePort) or an address the node routes on eth0
// (a LoadBalancer), so the kernel sizes segments for loopback or eth0.
// kube-proxy then sends them into the pod network, whose path MTU is
// lower (1400 to a pod on another node through flannel's VXLAN, measured).
// Path MTU discovery fixes later connections, but the first one to a pod
// stalls after a few KB.
func handle(client *net.TCPConn, mss int) {
	defer client.Close()
	dst, err := originalDst(client)
	if err != nil {
		log.Printf("%s: original destination: %v", client.RemoteAddr(), err)
		return
	}
	d := net.Dialer{Timeout: 10 * time.Second, Control: func(_, _ string, rc syscall.RawConn) error {
		if mss <= 0 {
			return nil
		}
		var serr error
		if err := rc.Control(func(fd uintptr) {
			serr = syscall.SetsockoptInt(int(fd), syscall.IPPROTO_TCP, syscall.TCP_MAXSEG, mss)
		}); err != nil {
			return err
		}
		return serr
	}}
	b, err := d.Dial("tcp4", dst)
	if err != nil {
		log.Printf("%s -> %s: %v", client.RemoteAddr(), dst, err)
		return
	}
	backend := b.(*net.TCPConn)
	defer backend.Close()
	pipe(client, backend)
}

// pipe copies both ways. EOF on one side is passed on as a half-close, so a
// response can still follow a finished upload. An error ends both sides.
func pipe(a, b *net.TCPConn) {
	errc := make(chan error, 2)
	cp := func(dst, src *net.TCPConn) {
		_, err := io.Copy(dst, src)
		dst.CloseWrite()
		errc <- err
	}
	go cp(b, a)
	go cp(a, b)
	if err := <-errc; err != nil {
		a.SetDeadline(time.Now())
		b.SetDeadline(time.Now())
	}
	<-errc
}
