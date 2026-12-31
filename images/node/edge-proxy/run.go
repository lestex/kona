package main

import (
	"context"
	"fmt"
	"log"
	"net"
	"os"
	"sync"
	"time"
)

type config struct {
	port       int
	iface      string
	nodePorts  string
	kubectl    string
	kubeconfig string
	backendMSS int
}

func run(ctx context.Context, cfg config) error {
	route, err := os.ReadFile("/proc/net/route")
	if err != nil {
		return err
	}
	gw, err := defaultGateway(string(route), cfg.iface)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp4", fmt.Sprintf(":%d", cfg.port))
	if err != nil {
		return err
	}
	defer ln.Close()

	nat := iptables{}
	rules := ruleSet{port: cfg.port, gateway: gw, nodePorts: cfg.nodePorts}
	var mu sync.Mutex
	apply := func(lbs []string) {
		mu.Lock()
		defer mu.Unlock()
		rules.loadBalancers = lbs
		if err := nat.sync(rules, cfg.iface); err != nil {
			log.Printf("iptables: %v", err)
		}
	}
	apply(nil)
	defer func() {
		if err := nat.remove(cfg.iface); err != nil {
			log.Printf("remove rules: %v", err)
		}
	}()
	log.Printf("redirecting TCP from %s (except the gateway %s) for NodePorts %s and LoadBalancer addresses to :%d",
		cfg.iface, gw, cfg.nodePorts, cfg.port)

	// Re-check the rules now and then: kube-proxy or an admin may have
	// moved or flushed them.
	go func() {
		t := time.NewTicker(10 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				mu.Lock()
				lbs := rules.loadBalancers
				mu.Unlock()
				apply(lbs)
			}
		}
	}()
	go watchServices(ctx, cfg.kubectl, cfg.kubeconfig, apply)
	go func() {
		<-ctx.Done()
		ln.Close()
	}()
	return serve(ctx, ln, cfg.backendMSS)
}
