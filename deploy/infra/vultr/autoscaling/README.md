# Cluster Autoscaler on Vultr (window item)

Autoscaled k3s workers for w1, whose server Cluster API does not manage. Pieces: Cluster API
v1.14.4, `cluster-api-k3s` v0.5.1, [CAPVULTR](https://github.com/vultr/cluster-api-provider-vultr)
v0.6.0, [vultr-cloud-controller-manager](https://github.com/vultr/vultr-cloud-controller-manager)
v0.19.0 and Cluster Autoscaler (`clusterapi`, the 1.37 line, to match k3s). The management cluster is the Platform
(decided for the window; it has cert-manager already, which `clusterctl init` leaves alone). **Not yet run on Vultr**; "Checked locally" lists what has run.

## How the new node reaches w1

w1's Cilium is told the apiserver at w1's public address, and the workload Firewall group admits
6443 only from the Platform and the admin. `admit.sh` attaches the group to each new instance and
adds /32 rules for 6443, 10250 and 4240/tcp and 8472/udp between it and w1, and removes them
when the node is gone. A per-address Firewall does not suit nodes that come and go: that stays
a product gap (below).

## Before the window

- A **snapshot** to boot from: the provider takes no OS id. Make it in the small window before the main
  one (TODO Phase 1c), from a fresh VM, never from one `clusters create` has run on (every worker
  would boot as a k3s server), having run `cloud-init clean --logs --machine-id`. Wait until the snapshot is
  complete. `PLAN` needs a disk at least as large as the source's; `workers.yaml.tmpl` installs gVisor at boot. Billed per GB
  per month: delete it after the window.
- A **separate Vultr API key** limited to servers (a sub-user), for CAPVULTR, the CCM and
  `admit.sh`; revoke it after the window. Its allowlist needs the Platform's reserved IP, w1's IP
  (CCM) and the operator's (`admit.sh`).

## Steps

1. Management cluster: `clusterctl init` with core v1.14.4 and the k3s bootstrap and control-plane
   providers v0.5.1. Apply CAPVULTR's `infrastructure-components.yaml` with the API key
   (base64) in `VULTR_API_KEY`, delete its `kube-rbac-proxy` container, and set
   `VULTR_MACHINE_ONLY=true` on the manager.
2. In the namespace of the manifests, create the Secrets `w1-token` (key `value`: a bootstrap token from
   `k3s token create --ttl 3h` on w1, not the server's node token: it goes into the new node's
   user data) and `w1-kubeconfig` (key `value`), both of type `cluster.x-k8s.io/secret` with the
   label `cluster.x-k8s.io/cluster-name=w1`.
3. Set the variables of `workers.yaml.tmpl` and apply it:
   `envsubst '$CLUSTER $SERVER_HOST $REGION $PLAN $SNAPSHOT_ID $VPC_ID $FIREWALL_GROUP_ID $SSH_KEY_ID $NODE_CPU $NODE_MEMORY $K3S_VERSION' < workers.yaml.tmpl | kubectl apply -f -`
   (`CLUSTER=w1`, `SERVER_HOST` is w1's public name or address, as in its certificate).
4. Write the two statuses nothing else writes:

   ```sh
   kubectl patch cluster w1 --subresource=status --type=merge -p '{"status":{"initialization":{"controlPlaneInitialized":true}}}'
   kubectl patch vultrcluster w1 --subresource=status --type=merge -p '{"status":{"initialization":{"provisioned":true},"ready":true}}'
   ```

   Cluster API also needs the **condition** `ControlPlaneInitialized` to be `True`, or no Machine ever
   gets a `nodeRef`. Once `True` it stays:

   ```sh
   i=$(kubectl get cluster w1 -o json | jq '.status.conditions | map(.type) | index("ControlPlaneInitialized")')
   kubectl patch cluster w1 --subresource=status --type=json -p "[
     {\"op\":\"replace\",\"path\":\"/status/conditions/$i/status\",\"value\":\"True\"},
     {\"op\":\"replace\",\"path\":\"/status/conditions/$i/reason\",\"value\":\"Initialized\"},
     {\"op\":\"replace\",\"path\":\"/status/conditions/$i/message\",\"value\":\"\"}]"
   ```

5. On w1, install the CCM from the `v0.19.0.yml` release manifest of the CCM repository with
   `--controllers=cloud-node-lifecycle-controller` and `--secure-port=0` added (k3s's own cloud
   controller already listens on 10258, so without it the CCM crash-loops): it then only deletes Nodes whose
   instance is gone (no node initialization, no Load Balancer service controller). k3s's own
   controller keeps initializing nodes.
6. `envsubst '$CLUSTER $NAMESPACE' < autoscaler.yaml.tmpl | kubectl apply -f -` on the management
   cluster.
7. On the operator's machine, keep admitting nodes while autoscaling (CAPVULTR has a
   `firewall_group_id` field but never sends it, and it appends `ufw disable`, so a new node is
   open on its public addresses until this runs):

   ```sh
   export VULTR_API_KEY FIREWALL_GROUP_ID=<workload group> SERVER_IP=<w1 public IPv4>
   watch -n 20 ./admit.sh w1
   ```

8. Apply `scale-up-test.yaml` to w1 and judge by the TODO's pass criteria. Delete it to see the
   node removed.

The token is readable in the node's user data at `169.254.169.254` until it expires. Tenant
Pods are kept from it only by the orchestrator's `169.254.0.0/16` egress deny (a gVisor Pod with no
NetworkPolicy reaches it, Phase 1c), which Phase 5 still has to confirm on Vultr.

## Teardown (before `tofu destroy`)

Tofu does not know the autoscaled instances. Scale the MachineDeployment to 0, wait until the API
lists none of them, run `admit.sh` once more, then delete the snapshot.

## Checked locally (2026-12-10: throwaway Kind and containers, a fake Vultr API)

- CAPI v1.14 rejects a Cluster without `infrastructureRef`. With the paused VultrCluster and the
  two statuses, the machine is created and no Load Balancer request is made.
- The create request carries the snapshot, plan, VPC and SSH key, **no firewall group**, and
  `enable_ipv6: true`.
- The bootstrap data renders with `cloud-init devel render`, passes its schema, and its commands
  pass `sh -n` and `dash -n`.
- Scaling to 0 deletes the instance through the API.
- A Pod that fits no server node makes Cluster Autoscaler 1.37.0 (against k3s 1.37) scale the
  MachineDeployment from 0 to 1, and the provider sends one create request.
- `admit.sh` against a fake API (`admit_test.go`); its field names and the `tag` filter match
  govultr's.
- `clusterctl init` skips an installed cert-manager v1.21.3 and leaves it unchanged.
- A k3s 1.37 agent with `cloud-provider=external` and the drop-in becomes Ready, with
  providerID `vultr://<id>` and no uninitialized taint.
- A k3s agent joins with a `k3s token create` token.
- The k3s drop-in makes the Node's providerID `vultr://<id>`.
- The CCM deletes a NotReady `vultr://` Node whose instance is "not found" and leaves `k3s://`
  Nodes, logging an error for each NotReady one. It needs the Vultr metadata service to start.

Only Vultr can show: that a node boots from the snapshot and becomes Ready, gVisor on it, the
real API's "not found" message, the `instance-v2-id` of `/v1.json`, and the network path to w1 with the rules
`admit.sh` adds. Scale-down by Cluster Autoscaler was checked on 2026-12-04 with another provider.

## Not ready for production

The join token expires and nothing renews it; the Firewall group and the rules come from a loop
on an operator's machine; two statuses are written by hand. Where the management cluster runs in
production is not decided (the Platform is proposed).
