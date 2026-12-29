---
title: "Add-ons"
linkTitle: "Add-ons"
weight: 4
---
Both distros come with the same add-ons. k3s bundles them; on kubeadm, kona
installs the versions k3s ships, and MetalLB for LoadBalancer Services
(`versions.env`, manifests in `internal/addon/manifests`). `kona verify cluster` checks each one.

kubeadm clusters made by an older kona don't have them, and `verify` skips
the checks there. Recreate the cluster to get them.

## Storage

[local-path-provisioner](https://github.com/rancher/local-path-provisioner)
with the default StorageClass `local-path`, so a PVC that names no class
just binds:

```yaml
apiVersion: v1
kind: PersistentVolumeClaim
metadata: {name: data}
spec:
  accessModes: [ReadWriteOnce]
  resources: {requests: {storage: 1Gi}}
```

- The volume is created when the first pod using it is scheduled, on that
  pod's node, and the pod stays tied to that node.
- It's a directory on the node's disk (`/var/lib/rancher/k3s/storage` on
  k3s, `/var/lib/kona/storage` on kubeadm). It survives
  `kona stop` and `kona start`, and is gone with the node.
- The requested size isn't enforced.

## Metrics

[metrics-server](https://github.com/kubernetes-sigs/metrics-server) serves
`kubectl top nodes`, `kubectl top pods` and the CPU and memory targets of a
HorizontalPodAutoscaler.

On kubeadm it runs with `--kubelet-insecure-tls`: kubeadm's kubelets serve
self-signed certificates, which it has no CA to check against. (k3s signs its
kubelets' certificates with the cluster CA.) That traffic stays on the
cluster's own network on your Mac.

## LoadBalancer Services

A Service with `type: LoadBalancer` gets an address you can open from your
Mac, with no port forwarding:

```sh
kubectl expose deployment web --type=LoadBalancer --port=80
kubectl get service web      # EXTERNAL-IP
```

The two distros do it differently:

| | k3s: ServiceLB | kubeadm: [MetalLB](https://metallb.io) |
|---|---|---|
| Address | every node's own IP | one address per Service, from `.210`-`.239` of the cluster's subnet |
| Same port on two Services | the second one stays pending | fine |
| When a node stops | use another node's IP | another node takes the address over |
| How | a pod on each node holding the port; part of the k3s binary | a speaker on each node answers ARP for the address |

Both work with flannel and with Cilium. `verify` warns about Services that
have no address, and leaves out those with their own `loadBalancerClass`.

Uploads from *another `container` VM* on the cluster's network need help
on every node, because of a vmnet bug
([vmnet TSO super-frames](../reference/failure-modes.md#vmnet-tso-super-frames)).
On Cilium clusters eBPF host routing handles them. On flannel clusters
`kona-edge-proxy` on each node takes them and opens a new connection to the
Service, so the pod sees the node's address as the client's.
