# RWX StorageClass check on Vultr (Longhorn)

A throwaway 4-node k3s cluster that answers one question: can Longhorn RWX back minerva's
ReadWriteMany Volumes (ADR-0176 decision 8; checklist: Phase 5 of
[volume-rwx-implementation-todo.md](../../../docs/todo/volume-rwx-implementation-todo.md)). It is not minerva:
plain k3s with flannel, gVisor, metrics-server, no DNS, no TLS. Everything is reached by IP.

| Node | Role | Plan | What it is for |
|---|---|---|---|
| s1, s2, s3 | storage | vc2-2c-4gb | Longhorn replicas; s1 also runs the k3s server |
| c1 | client | vc2-4c-8gb | the Workspace side: gVisor Pods; no replicas |

About $0.14 an hour together. A stopped instance still bills: destroy it.

## One window

```sh
export VULTR_API_KEY=$(cat ~/.config/minerva/vultr.token)   # the workstation's address must be on the key's access list
cd deploy/infra/vultr-rwx
cp terraform.tfvars.example terraform.tfvars                 # admin_cidrs = this workstation, ssh_public_key
tofu init && tofu apply                                      # STARTS BILLING
./window.sh all                                              # about 1.5 to 2 hours; results in tmp/rwx-check/*.log
tofu destroy                                                 # run it twice: the reserved IP is refused while its server still exists. Then confirm with the API that nothing is left
```

`window.sh` runs the phases in an order that leaves the destructive one (a replica node powered off)
for last; any phase can be re-run alone (`./window.sh workload`). Set `SSH_KEY` if the key is not
the agent's. `WORKLOAD_SCS="lh-rwx-r2 lh-rwx-r3"` repeats the workload timing per StorageClass.

| Phase | Checklist item | What is recorded |
|---|---|---|
| `check` | visibility, capacity | `scripts/volume-rwx-check.sh` for 1, 2, 3 replicas: gVisor on c1 against runc on s2, runc against runc, gVisor against runc on one node |
| `capacity` | capacity limit | a 256MiB claim filled with 1GiB of writes fails at its size; a neighbour Volume is untouched |
| `usage` | disk per replica count | node disk growth for 512MiB written, with 1, 2 and 3 replicas |
| `workload` | durations | clone, `git clone --shared`, commit, `go build`, `go test`, a 25k-file checkout: on the Volume against a local emptyDir |
| `bare` | repository sharing | a bare repository (`BARE_SRC=<git clone --bare>`) on the Volume, Workspaces with local working trees: clone/status/push, 4 at once, push-to-visible lag, and a working tree on the Volume per mount option |
| `expand` | expansion | time until a gVisor Pod and a runc Pod on another node see the grown size |
| `resident` | resident cost | Longhorn idle against `RWX_N` (10) attached RWX Volumes: CPU and memory per pod and node, share-manager count |
| `failure` | share-manager recovery | the share-manager killed under a 100ms writer: longest write gap, failed writes; then a replica node powered off |

## Before the window (done without billing)

`tofu test` checks the layout and that every node's cloud-config parses; `window.sh` and
`workload-steps.sh` pass `bash -n`; the generated Pod YAML was parsed. **Not tried on a real
cluster**: cloud-init on Vultr's image, the k3s version in `variables.tf`, the Longhorn 1.13.1
values, `golang:1.27`, the two GitHub clones. A phase that fails for such a reason is fixed in the
window and the fix written back here.

## Traps

- Longhorn needs `open-iscsi` (and `iscsid` running), `nfs-common` for RWX, and no `multipathd`; cloud-init does all three.
- Replicas land only on nodes labelled `node.longhorn.io/create-default-disk=true` (the storage nodes).
- The `failure` phase breaks the cluster on purpose and ends with a node off; run it last, then destroy.
- The k3s join token is in user_data, readable from the metadata service: acceptable only because the cluster is destroyed after the window.
