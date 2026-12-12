---
title: "Add-ons"
linkTitle: "Add-ons"
weight: 4
---
Both distros come with the same add-ons. k3s bundles them; on kubeadm, kona
installs the versions k3s ships (`versions.env`, manifests in
`internal/addon/manifests`). `kona verify cluster` checks each one.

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
