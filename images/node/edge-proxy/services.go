package main

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net"
	"os/exec"
	"slices"
	"strconv"
	"time"
)

// event is one line of `kubectl get services --watch --output-watch-events
// -o json`.
type event struct {
	Type   string  `json:"type"`
	Object service `json:"object"`
}

type service struct {
	Metadata struct {
		Namespace string `json:"namespace"`
		Name      string `json:"name"`
	} `json:"metadata"`
	Spec struct {
		Type  string `json:"type"`
		Ports []struct {
			Port     int    `json:"port"`
			Protocol string `json:"protocol"`
		} `json:"ports"`
	} `json:"spec"`
	Status struct {
		LoadBalancer struct {
			Ingress []struct {
				IP string `json:"ip"`
			} `json:"ingress"`
		} `json:"loadBalancer"`
	} `json:"status"`
}

// addresses returns the "ip:port" pairs a LoadBalancer Service takes TCP on.
func (s service) addresses() []string {
	if s.Spec.Type != "LoadBalancer" {
		return nil
	}
	var out []string
	for _, in := range s.Status.LoadBalancer.Ingress {
		if net.ParseIP(in.IP).To4() == nil {
			continue
		}
		for _, p := range s.Spec.Ports {
			if p.Protocol == "" || p.Protocol == "TCP" {
				out = append(out, net.JoinHostPort(in.IP, strconv.Itoa(p.Port)))
			}
		}
	}
	return out
}

// tracker folds watch events into the set of LoadBalancer addresses.
type tracker map[string][]string // namespace/name -> addresses

func (t tracker) add(e event) {
	key := e.Object.Metadata.Namespace + "/" + e.Object.Metadata.Name
	switch e.Type {
	case "ADDED", "MODIFIED":
		if a := e.Object.addresses(); len(a) > 0 {
			t[key] = a
		} else {
			delete(t, key)
		}
	case "DELETED":
		delete(t, key)
	}
}

func (t tracker) addresses() []string {
	var out []string
	for _, a := range t {
		out = append(out, a...)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// follow reads watch events from r until it ends, calling apply whenever
// the set of addresses changes.
func follow(r io.Reader, apply func([]string)) error {
	dec := json.NewDecoder(r)
	t := tracker{}
	var last []string
	for {
		var e event
		if err := dec.Decode(&e); err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		t.add(e)
		if a := t.addresses(); !slices.Equal(a, last) {
			last = a
			apply(a)
		}
	}
}

// watchServices keeps a Service watch running with the node's kubelet
// credentials, which may list Services. The kubeconfig appears only once
// the kubelet has joined, and the watch ends with the API server's timeout,
// so it is restarted; each run starts with every Service ADDED again.
func watchServices(ctx context.Context, kubectl, kubeconfig string, apply func([]string)) {
	failing := false
	for ctx.Err() == nil {
		cmd := exec.CommandContext(ctx, kubectl, "--kubeconfig", kubeconfig,
			"get", "services", "--all-namespaces", "--watch", "--output-watch-events", "-o", "json")
		out, err := cmd.StdoutPipe()
		if err == nil {
			err = cmd.Start()
		}
		if err == nil {
			err = follow(out, apply)
			if werr := cmd.Wait(); err == nil {
				err = werr
			}
		}
		switch {
		case ctx.Err() != nil:
			return
		case err != nil && !failing:
			log.Printf("watching Services: %v (retrying)", err)
			failing = true
		case err == nil && failing:
			failing = false
		}
		select {
		case <-ctx.Done():
		case <-time.After(2 * time.Second):
		}
	}
}
