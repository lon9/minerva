# Storage cluster (SeaweedFS only)

Files for a Kubernetes cluster that holds nothing but SeaweedFS and its entrance. Design:
[storage-cluster-separation-design.md](../../../docs/design/storage-cluster-separation-design.md);
checklist: [storage-cluster-separation-implementation-todo.md](../../../docs/todo/storage-cluster-separation-implementation-todo.md).

1. Install Traefik (upstream chart, `websecure` entryPoint, `kubernetesCRD` provider with
   `allowCrossNamespace: true`, since the route in `traefik` targets the Service in `storage`).
   If the cluster already has another Traefik, install this one in its own namespace with
   `ingressClass.enabled=false` (the IngressClass is cluster-scoped and would collide), and set
   `networkPolicy.traefikNamespace` of the SeaweedFS release to that namespace. Verified on Kind with
   `--set providers.kubernetesCRD.allowCrossNamespace=true --set providers.kubernetesIngress.enabled=false
   --set ingressClass.enabled=false --set service.type=NodePort --set ports.websecure.nodePort=30443`.
2. Create the `seaweedfs-s3` Secret (`s3.json`, `iam.json`) in `storage`, then install
   `deploy/helm/seaweedfs` with `seaweedfs-values.yaml`.
3. Fill the placeholders in `s3-ingress.yaml` and apply it.
4. On the Platform, point `global.storage.internalS3Endpoint` at `https://<S3 host>` and register the
   `default` StorageCell (`deploy/helm/storage-cell`) with the same host as its endpoints.

5. Monitoring: install `deploy/helm/prometheus` with `prometheus-values.yaml` in `monitoring` (and the same Alertmanager
   webhook Secret as the Platform). The Platform adds `federations` to its own Prometheus values.
6. Filer metadata backup: `filer.snapshot.enabled=true` on the `seaweedfs` release (CSI VolumeSnapshot).
   Restore steps: RUNBOOK, "Dedicated Storage cluster".

Cilium `fromEntities: world` (for a Storage cluster reached without a load balancer or Ingress) is
deliberately not provided: the production path is Traefik behind a load balancer. The Kind spike needed
it only because a NodePort arrives as `world` after SNAT.

Tenant Environment Namespaces on a Platform whose egress denies the Storage cluster's address range
need `PLATFORM_STORAGE_CIDRS` (chart `config.storageCIDRs`). Also list the ingress IP in
`config.storageAddrs` (`PLATFORM_STORAGE_ADDRS`): the orchestrator then refuses to start when that IP
lies inside the deny ranges and no `storageCIDRs` entry covers it, instead of silently cutting
tenants off from S3.
