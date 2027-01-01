# Multi-cluster test environment on Vultr

Single-node k3s clusters, one VM each, all amd64 (Vultr has no arm64): the Platform, a dedicated
Storage cluster (SeaweedFS behind Traefik, ADR-0149), a dedicated Tenant NATS cluster (ADR-0150), and
the workload clusters (`w1`, and `w2` only for the part of the window that needs it). No managed
Kubernetes and no load balancer: Traefik or NATS takes the node's ports, and on the Platform Caddy
terminates TLS for the web entryPoint (ADR-0145). Only the Platform has a reserved IP. Create it for
a test, then destroy it.

Plan: [multicluster-cloud-test-plan.md](../../../docs/design/multicluster-cloud-test-plan.md).
Checklist: [vultr-multicluster-test-env-implementation-todo.md](../../../docs/todo/vultr-multicluster-test-env-implementation-todo.md).

**Applied on Vultr in two billed windows (2026-12-12), both destroyed afterwards.** This directory
was the OCI environment until the OCI account was suspended (2026-12-09); the Tofu files were
rewritten for Vultr, and `wire/`, `values/` and the runbook were carried over. Some fixes made after
the windows were checked only in Kind or locally; the checklist's unchecked items are what remains.
The rows of [What is verified](#what-is-verified) dated before 2026-12-10
were done on OCI (the OCI files: `git show 141dcc13:deploy/infra/vultr/main.tf`). How to run the
environment day to day, and its traps, is in the
[test environment runbook](../../../docs/guides/vultr-test-env-runbook.md).

**Two layouts, chosen by `clusters`.** With the `storage` and `nats` keys (the default), Tofu, `wire.sh`
and the helmfiles build the separated layout: SeaweedFS on the Storage cluster behind its own
Traefik (`s3.<domain>`), the Tenant NATS on the NATS cluster (`nats.<domain>:4222`, a hostPort), and
neither on the Platform. Without them, the same commands build the co-located layout (Storage and
Tenant NATS on the Platform, as on OCI). `wire.sh` reads which one from the outputs' `nodes[*].role`.
**Apps share the Console's registrable domain here** (`apps.<domain>` and `<id>.apps.<domain>` beside
`console.<domain>`). Without a Public Suffix List entry that does not meet the rule for letting
others deploy (RUNBOOK, "Tenant hostnames per workload cluster", step 4): keep this a throwaway test
environment, and do not copy the layout into an installation without that entry.

## Layout

| File | What it does |
|---|---|
| `*.tf` | VPC, one firewall group per role, VMs, the Platform's reserved IP, Cloudflare A records |
| `cloud-init.yaml.tftpl` | The `ubuntu` login, k3s, Cilium, gVisor, anonymous issuer discovery, Caddy (Platform) |
| `bare-cloud-init.yaml.tftpl` | A bare node: the `ubuntu` login only |
| `wire/wire.sh`, `wire/lib.sh` | Cross-cluster trust, `kube-clusters` Secrets, CA bundles, client certificates, per-cluster Helm values |
| `wire/data.sh` | The same for the Storage and NATS clusters: their values, upstream Traefik, the S3 and `/federate` routes, and what changes on the Platform and workload clusters with them |
| `wire/prereqs.sh` | The nodes' pull credentials for our images, what each cluster needs before its helmfile, the registry credential provider, the bootstrap |
| `values/*.yaml` | The overlays all clusters share, as templates (`__PLATFORM_DOMAIN__`, `__IMAGE_REGISTRY__`, `__IMAGE_TAG__`) |
| `deploy/helmfile/{platform,workload,storage,nats}-cluster.yaml.gotmpl` | Releases, in order (the Platform's skips `nats-tenant` when `wire.sh env platform` exports `MINERVA_DEDICATED_NATS_CLUSTER`) |

## Credentials

- Vultr: `export VULTR_API_KEY=$(cat ~/.config/minerva/vultr.token)`. The API admits a key only from
  the addresses on its access list (account settings): add the workstation's, the same one as
  `admin_cidrs`. When it changes, update both (the list in the console, `admin_cidrs` with an apply).
- Cloudflare: `export CLOUDFLARE_API_TOKEN=$(cat ~/.config/minerva/cloudflare.token)`. The token needs
  only Zone > DNS > Edit on the one zone. Delete it in the dashboard after the test.
- The clusters need the same Cloudflare token for DNS-01. `wire.sh prereqs` reads it from
  `MINERVA_CLOUDFLARE_TOKEN_FILE` (default `~/.config/minerva/cloudflare.token`) into a
  `cloudflare-api-token` Secret on the Platform (tenant NATS certificate) and on each workload
  cluster (tenant wildcard, custom domains). Destroying the VMs and revoking the token ends that.
- `wire.sh prereqs` also copies `ALERTMANAGER_WEBHOOK_URL` from the repository `.env`, if set, into
  `monitoring/alertmanager-webhook` on the Platform and on each workload cluster, so their alerts
  go to that channel. Without it the Secret holds an unreachable placeholder.
- Our images are private on `ghcr.io`. Two classic personal access tokens (ghcr.io accepts no other
  kind): one with `write:packages` for `docker login ghcr.io` on the workstation, and one with only
  `read:packages` in `~/.config/minerva/ghcr-pull.token` (mode 0600) for the nodes.
  `wire.sh registry-auth` writes it to `/etc/rancher/k3s/registries.yaml` on every node, for
  `ghcr.io` only; it is not in the Tofu state or cloud-init. **containerd uses it for any Pod's pull
  from `ghcr.io`**, so whoever can name an image in a Pod can run any package the token can read,
  and a classic token's `read:packages` is not limited to ours. Acceptable only while the tester is
  the only tenant; revoke the token after the test.
- `cp terraform.tfvars.example terraform.tfvars` and fill it in (git-ignored). Never put a token in it.
- The state is local (`terraform.tfstate`, git-ignored) and holds addresses. Keep it private.

## Commands (from the repository root)

```sh
make cloud-test-check    # offline: tofu fmt/validate/test and the Go tests, no credentials
make cloud-test-plan     # needs credentials, creates nothing
make cloud-test-up       # STARTS BILLING; tofu asks before applying
make cloud-test-down     # stops it; tofu asks before destroying
```

Set `MINERVA_MC_ADMIN_CIDRS` to the same ranges as `admin_cidrs` (space separated) before `wire.sh
values`: the NATS cluster's NetworkPolicy then admits the workstation as the firewall does (e2e
against the real NATS, checking the certificate). Without it, only the Platform and the workload
nodes (bare ones included) may connect.

`clusters` decides which nodes exist: the default is the four that stay for the whole window
(Platform, Storage, NATS, `w1`). Add `w2`, or the bare node, in `terraform.tfvars` for the step that
needs it and remove it afterwards (an apply destroys a removed key). A stopped Vultr instance is
still billed; only a destroyed one is not. For the small check window (Phase 1c), set two of the
smallest workload nodes (the example has the lines); do not run `wire.sh` for it.

A cluster with `bare = true` is a plain Ubuntu 24.04 VM (cloud-init only adds the `ubuntu` login), for checking
`minerva-operator clusters create` (it installs k3s, Cilium and gVisor over SSH; the example has the
bare line). It has the workload network rules, DNS names and address of a workload
cluster, but is left out of `workload_cluster_ids`, so `wire.sh` does not configure it: use `clusters
create`, `join`, `verify` and `activate` on it instead.

Editing `cloud-init.yaml.tftpl` does not change a running node. Replace it explicitly:
`tofu apply -replace='vultr_instance.node["w2"]'` (then remove its line from
`~/.local/state/minerva/vultr-mc/known_hosts`). While rebuilding often, set `caddy_acme_ca` to Let's
Encrypt's staging directory.

## Order of a full run

Helm values come in four layers, all rendered outside the repository under the state directory
(`~/.local/state/minerva/vultr-mc`): the dev stack's `stack-values` with our images and Hydra issuer,
the `values/` overlays, the per-cluster ones, and what the bootstrap learns (client ids, login
providers). `wire.sh env CLUSTER` exports their directories for the helmfiles.

Before starting:

- Push the images (`images` does not include zot's credential sidecar; Vultr is amd64 only):

  ```sh
  make images image-registry-s3-credentials PLATFORMS=linux/amd64 \
    IMAGE_REGISTRY=ghcr.io/<owner>/minerva IMAGE_OUTPUT=--push
  ```

- Set `MINERVA_IMAGE_REGISTRY=ghcr.io/<owner>/minerva` (required: the dev stack's name for the
  images, `ghcr.io/minerva`, is another account's) and, if not `0.1.0`, `MINERVA_IMAGE_TAG`. Both
  must stay set for every `wire.sh` run. The user name sent with the token is `<owner>`; set
  `MINERVA_REGISTRY_USER` if the token belongs to someone else (an organization's namespace).
- MCP clients connect to `https://mcp.<domain>/`. It is open to the internet; the adapter itself
  checks the Bearer token, and Traefik puts no rate limit on that route.
- At Google or GitHub, register `https://console.<domain>/iam/login/callback` on the OAuth client.
- Write the login provider settings to `~/.local/state/minerva/vultr-mc/bootstrap/login.env`
  (mode 0600; the variables of `docs/guides/RUNBOOK.md`). **Without that file, `prereqs` reads the
  repository's `.env`**, so a development login client and Operator email would be installed.
  With neither, nobody can sign in.

- Optional, for private repositories (ADR-0121): create a GitHub App for the test domain
  (`docs/guides/RUNBOOK.md`; Setup URL `https://console.<domain>/github-app/callback`, webhook URL
  `https://api.<domain>/webhooks/github-app`) and write `bootstrap/github-app.env` under the state
  directory (mode 0600) with the RUNBOOK's keys, including `GITHUB_APP_WEBHOOK_SECRET`.
  `prereqs platform` installs it. Not run on any cluster in this form.

```sh
make cloud-test-up
export MINERVA_ACME_EMAIL=...    # MINERVA_ACME_SERVER=<staging directory> while rebuilding often
W=deploy/infra/vultr/wire/wire.sh
$W pre-helm                      # kubeconfigs, trust, registry-auth, Helm values, Secrets and CA bundle
# Separated layout only (skip both lines without the storage and nats keys):
$W prereqs storage               # cert-manager, DNS-01, Traefik, SeaweedFS and its keys, s3 and /federate routes
$W prereqs nats                  # cert-manager, DNS-01, Traefik (/federate), the nats.<domain> certificate
$W prereqs platform              # cert-manager, DNS-01, Secrets; co-located: SeaweedFS, NATS certificate and name;
                                 # separated: the NATS operator's Secrets split between it and the NATS cluster
eval "$($W env platform)"
helmfile -f deploy/helmfile/platform-cluster.yaml.gotmpl sync
for c in storage nats; do        # separated layout only: after `prereqs platform` (nats-tenant-auth)
  eval "$($W env $c)"
  helmfile -f deploy/helmfile/$c-cluster.yaml.gotmpl sync
done
$W mtls                          # needs cert-manager; copies certificates and the server CA
for c in w1 w2; do
  $W prereqs $c                  # cert-manager, DNS-01 and tenant wildcard, placeholders, Knative
  $W pull-credentials $c         # restarts k3s on the node
  eval "$($W env $c)"
  helmfile -f deploy/helmfile/workload-cluster.yaml.gotmpl sync
done
```

Then the bootstrap (trusted ServiceAccounts, their Hydra clients, permission catalogs), which needs
a signed-in Platform Operator. The Operator API is not public, so keep a port-forward running:

```sh
eval "$($W env platform)"
kubectl -n traefik port-forward svc/traefik-internal 8001:8001 &
minerva-operator config profiles create vultr --url https://console.<domain>
minerva-operator auth login --profile vultr
$W bootstrap                     # applies the new values to the Platform; can be run again
for c in w1 w2; do               # once more, so they read their client ids
  eval "$($W env $c)"
  helmfile -f deploy/helmfile/workload-cluster.yaml.gotmpl sync
done
# The workload clusters registered as STANDBY: no Project lands anywhere until one is ACTIVE
# (ADR-0146). First check each (every Pod Ready, a RuntimeClass gvisor Pod runs, the Platform
# reaches it): recording the check is your statement that it passed, nothing re-checks it.
for c in w1 w2; do
  fp=$(minerva-operator --profile vultr clusters list -o json |
    jq -r --arg c "$c" '.[] | select(.clusterId == $c) | .connectionFingerprint')
  minerva-operator --profile vultr clusters record-verification "$c" --fingerprint "$fp"
  minerva-operator --profile vultr clusters set-state "$c" ACTIVE
done
# ... verification ...
$W evidence                      # before anything is destroyed (see below)
make cloud-test-down
```

- `wire.sh evidence [CLUSTER...]` saves what is gone with a cluster into `evidence/<time>/` under the
  state directory (files 0600): node logs (cloud-init, k3s) over SSH, and with the cluster's
  kubeconfig the resources, events, Pod logs (previous ones included), our custom resources and the
  last 24 hours of a few Prometheus series (`MINERVA_MC_EVIDENCE_HOURS`). Run it before destroying
  `w2` or the bare node too. It never asks for Secrets or ConfigMaps, blanks env values and Config values (`ConfigRevision`) and replaces
  tokens, keys and passwords by pattern; **log text can still hold a secret no pattern matches, so
  read a directory before sharing it.** What it could not get is in `errors.txt` and the exit status.
  For a bare node after `clusters create`, copy its kubeconfig to `kubeconfig-<id>` in the state
  directory first.
- Until the bootstrap, some releases cannot become Ready (`zot`, `build-controller`, the database
  backup credentials); the helmfiles do not wait for them.
- The admission policies come with the `workload-rbac` release.
- Start `bootstrap` only once the port-forward listens, and reopen the port-forward after Traefik
  restarts.
- With `MINERVA_ACME_SERVER` set to staging, `pubsub-admin` rejects the tenant NATS certificate
  (`x509: certificate signed by unknown authority`): its clients use the system roots. Use the
  production directory for the run that checks Pub/Sub. The Storage and NATS clusters ignore it and
  always issue `s3.`, `nats.` and `federate-<id>.` from production: every Platform S3 consumer and the
  federation verify them with the system roots.
- New Projects land on `w1` (fill-first). To place one on `w2`, drain `w1`:
  `minerva-operator --profile vultr clusters set-state w1 DRAINING`. Back with `... w1 ACTIVE`.
- The Platform's own `default` cluster is not used (`defaultClusterUnused`): it stays `DRAINING`.
- Co-located: inside the Platform, CoreDNS resolves `nats.<domain>` to the tenant NATS Service. Tenant
  clients come through Traefik's SNI router and must connect TLS-first (`nats.TLSHandshakeFirst()`,
  `nats --tls-first`). Separated: every client, pubsub-admin included, connects to the NATS node by
  its public name; the server accepts TLS-first and INFO-first (`handshake_first: auto`), and
  `prereqs platform` removes the co-located CoreDNS override if one is left.
- Separated: `registry-auth` gives the Storage and NATS nodes no credentials, as they run upstream
  images only (a Go test pins this). Who may connect to NATS is narrowed twice: the firewall and the
  chart's `networkPolicy.clientFrom` (the Platform's and the workload nodes' addresses). Whether
  Cilium's hostPort keeps the client's address, which that NetworkPolicy and the `/federate`
  allow-list rely on, is not verified (window).

## Network

| To | Ports | From |
|---|---|---|
| every node | 22, 6443 | `admin_cidrs` |
| Platform, workload | 80, 443 | anywhere |
| Platform | 6443, 8002 (workload entryPoint); 4222 (tenant NATS) only without a NATS cluster | the workload nodes |
| workload | 6443 | the Platform |
| Storage | 443 (S3 through Traefik) | the Platform, the workload nodes, `admin_cidrs` |
| NATS | `nats_client_port` (4222, TLS first, a hostPort) | the Platform, the workload nodes, `admin_cidrs` |
| NATS | 443 (Traefik, `/federate` only) | the Platform |

One firewall group per role; a group drops what no rule admits. IPv4 only: the nodes have no IPv6.
Peers are admitted by both their public and their VPC address. **A firewall group does not filter
traffic inside the VPC** (Phase 1c, 2026-12-11): nodes reach every port of each other on their VPC
addresses, and removing a rule does not close established connections, so stop the Platform's
instance for TST-03 instead of relying on `isolate_platform`. cloud-init turns off the image's `ufw`. The Storage and NATS certificates
come from DNS-01, so those nodes do not open 80. NATS takes 4222 with a hostPort (a NodePort would be
outside k3s' range or change the URL). The Platform's Prometheus pulls `/federate` from
`federate-<id>.<domain>` through each data cluster's Traefik on 443 (public certificate, an IP
allow-list of the Platform's addresses); on the NATS cluster that Traefik carries nothing else.

The firewall groups cannot tell a tenant Pod from a controller: both leave with the node's address, which the
Platform admits to 6443 and 8002. So `wire.sh values` also gives each workload orchestrator the
nodes' public addresses with the ports tenants may use (`config.egressPortLimits`: 80 and 443, plus
4222 on the Platform; separated: no 4222 on the Platform, 443 on the Storage node and 4222 on the NATS
node). Checked by Go tests and on Kind's Cilium with a stand-in address, not on a
cloud VM. After adding or replacing a node, run `values` and the workload helmfile again, and the
NATS cluster's helmfile too: its NetworkPolicy names every node's address.

## Tenant isolation check

Run on `w1` and on `w2` (`deploy/helm/tenant-isolation-check`, ADR-0081). Each needs, on that
cluster: an Environment to run in, a second Environment, a Ready Function in each (neither
Environment suspended: its Functions then have no internal route, and the own one answers 404), a listening Pod or
Service in the first (`same-namespace`, expected open) and a listening Pod in the second
(`other-environment`, expected closed). A Pod made by hand must pass the tenant admission
(`runtimeClassName: gvisor`, restricted Pod Security).

```sh
$W isolation-values w1 <env namespace> <host:port in it> <host:port in the other one> \
  <function id> <other env namespace>/<function id>      # prints the two helm commands
```

The generated `own-function` and `other-function` probes request `/`. A Function that serves only
other paths answers its own probe with its own 404: change the two URLs in the generated file to a
path it answers 200 on (the playground Function: `/ping`).

**A closed probe also passes when nothing listens**, so show first that the targets answer, and
keep the output with the result:

- On the node (`ssh`), `nc -zvw5` connects to `169.254.169.254 80` and to the Platform's public and
  private addresses on 6443 and 8002. The Platform's private address on 80, 443 and 4222 should
  answer there too.
- On the node, 6443 and 10250 answer on its private address. On its public address they may be
  closed by the firewall group as well; then the probe cannot tell which of the two refused.
- The other Environment's Pod: run the check a second time inside that Environment with the roles
  swapped. Each peer is then `open` from its own Namespace in one run and `closed` from the other.
  (A Pod in `default` is no control here: an Environment admits no ingress from it.)
- The Kubernetes API, Prometheus, VictoriaLogs, `alertmanager` and Traefik's 8002: from a Pod
  outside the tenant Namespaces (`kubectl -n default run`).
- `traefik-internal`, `traefik-metrics` and `workload-auth` refused that Pod on Kind. Use
  `kubectl port-forward` to the Service and `curl` it: any HTTP status shows that it answers.
  A connection to the local port alone shows nothing, since `kubectl` itself accepts it.

The check Pod stays after the test, so `--logs` shows every `PASS` and `FAIL`; the next run replaces
it. `helm uninstall` leaves it too, so remove both:

```sh
helm uninstall isolation-check -n <env namespace>
kubectl -n <env namespace> delete pod isolation-check-isolation-check
```

## Platform isolation (TST-03)

**Cut the path by stopping the Platform instance.** `isolate_platform` (below) does not cut it:
on OCI, connections already established kept passing after their rule was removed (measured
2026-11-28; the timeline is in [ADR-0142](../../../docs/adr/0142-platform-outage-keeps-iam-endpoints-fail-closed-with-a-30-second-grace.md)).
Do this **after every other check**.

Before cutting:

- Prepare on each workload cluster a PUBLIC and an `IAM`-mode endpoint and a Function that can
  scale to zero. A Function with a schedule does not stay at zero, and an `IAM`-mode Function needs a
  token for every call.
- Issue the access token for the `IAM` calls **immediately before cutting** (the Platform issues it,
  so none can be had while it is stopped) and note when it expires. It lives 10 minutes (ADR-0139),
  no longer than the cut: after that the log turns to `401` whatever the cut does, so the `IAM`
  timeline counts only up to the expiry.
- Have a way to start the instance again that does not need the instance: the Vultr API with
  `VULTR_API_KEY` from the workstation, or the Vultr console. Check that
  `curl -fsS -H "Authorization: Bearer $VULTR_API_KEY" https://api.vultr.com/v2/instances/<id>` works first.
- On each workload node, log a TCP probe to the Platform's 443, 8002, 4222 and 6443 once a second.
  It is the record of when the path really changed.
- Record every endpoint once a second from the workstation, with the time:

  ```sh
  while sleep 1; do echo "$(date -u +%FT%TZ) public $(curl -s -o /dev/null -w '%{http_code}' -m 5 <url>)"; done | tee public.log
  ```

Cut (the instance id is in `tofu state show 'vultr_instance.node["platform"]'`; the public IP is
reserved, so it survives the stop):

```sh
date -u +%FT%TZ; curl -fsS -X POST -H "Authorization: Bearer $VULTR_API_KEY" https://api.vultr.com/v2/instances/<id>/halt
```

On OCI the probes failed on all four ports about 3 s after the request; the stop took about 2 min.
On Vultr (2026-12-12) `halt` made packets to the Platform drop rather than be refused: `PUBLIC`
endpoints kept answering 200, and `IAM` ones answered from the allow cache first and then, about
25 s in, `503` after 5 s. A stop also cuts the Platform's own calls to the workload apiservers.

While cut, for at least 10 minutes (longer than the 30 s allow cache of ADR-0142 and the 10 minute
bound of ADR-0139), record when each of these stops working:

- The PUBLIC and `IAM` endpoints (the logs above).
- A deleted Application Pod coming back. Each cluster has one node, so this stands in for a drain.
  The node keeps pulled images, so do it twice: as it is, and after removing the image
  (`sudo k3s crictl rmi <image>`), which makes the pull need the Platform's registry.
- A Function scaled to zero answering again.

Restore (`curl -fsS -X POST -H "Authorization: Bearer $VULTR_API_KEY" https://api.vultr.com/v2/instances/<id>/start`) and record when each
recovers without manual action; the times include the VM's boot. The `IAM` calls need a new token by
then: retry issuing one, record when it first succeeds (part of Hydra's recovery), and measure the
`IAM` endpoint with it. While the Platform was still starting, the CLI answered
`not authenticated; run minerva auth login`; no new login was needed. A Pod in `ImagePullBackOff`
comes back only at the kubelet's next retry, up to 5 minutes apart. Treat what has not recovered
10 minutes after the start as a finding. Write the timeline into ADR-0142.

### `isolate_platform`: blocks new connections only

`tofu apply -var isolate_platform=true` leaves the Platform node's firewall group admitting only `admin_cidrs`
(22, 6443, 80, 443) and its own addresses (80, 443); a plain apply restores the rules. Check that the
plan changes firewall rules only. On OCI (2026-11-28) new connections from the workload nodes failed within about 6 s, but
for the 99 s until the restore, data kept arriving at the Platform's 8002, 4222 and 9422 over the old
connections, and the `IAM` endpoints kept answering 200. The workload rule that admits the
Platform to 6443 stays, so the Platform still reaches the workload apiservers (in `tcpdump`, their
replies come from source port 6443). Use it to test what needs a **new** connection, not an outage.

## Rehearsing the wiring without a cloud

`wire.sh` takes two overrides: `MINERVA_MC_OUTPUTS` (a file shaped like `tofu output -json`) and
`MINERVA_MC_SSH` (a command called as `<command> <cluster> <remote command>`). With two
`rancher/k3s` containers on one Docker network (network aliases `api-<id>.<domain>`, port 6443
published, `kube-apiserver-arg: [anonymous-auth=true, ...]` in `/etc/rancher/k3s/config.yaml`, the
ClusterRoleBinding from cloud-init applied) and a `docker exec` shim as `MINERVA_MC_SSH` (map
`sudo systemctl restart k3s` to `docker restart`, answer `cloud-init status --wait` once k3s has
written its kubeconfig, and put a pass-through `sudo` in the containers), every step runs, including
`kubeconfigs`. Do not point it
at the Kind dev stack: it would overwrite that stack's `kube-clusters` and mTLS Secrets.
`values` needs `MINERVA_IMAGE_REGISTRY` here too, and `registry-auth` also
`MINERVA_REGISTRY_TOKEN_FILE`.

The helmfiles and the bootstrap also run on two such containers (2026-11-27). Besides the above:

- Give them fixed addresses on their own network (`registry-auth`, `trust` and `pull-credentials`
  restart them), and use their own `MINERVA_MC_STATE` and CLI profile.
- Run from a checkout without a `.env` (`git worktree add`): `prereqs` would otherwise copy the
  development webhook URL, and without `$MINERVA_MC_STATE/bootstrap/login.env` its login client,
  into the throwaway clusters.
- k3s' config is cloud-init's without the Cilium lines, plus `disable-network-policy: true`. With
  k3s' own policy controller, `iam-admin`'s migration Job was refused by Postgres every time and
  passed when delayed by 10 s: a new Pod is not yet admitted when it connects, and it does not
  retry. So no NetworkPolicy is enforced. Add stub `CiliumClusterwideNetworkPolicy` and
  `CiliumNetworkPolicy` CRDs.
- Without a public CA the Platform cannot verify `s3.`: give `storage-admin` and `zot` the stand-in
  CA (`SSL_CERT_FILE`), or `bootstrap` times out waiting for `zot`.
- The Docker network is private, so empty `egressPortLimits` in `w1`'s orchestrator values.
- Pods do not see Docker's network aliases: point k3s' `resolv-conf` at a CoreDNS container that
  forwards to `127.0.0.11`. On the workstation, a CONNECT proxy inside the network
  (`HTTPS_PROXY`) resolves the same names without `/etc/hosts`.
- Caddy runs in the Platform container's network namespace with `local_certs`; give the CLI its
  root through `SSL_CERT_FILE`.
- For a login without Google or GitHub, run a small OIDC issuer that signs in one user (as
  `e2e/mock_google_test.go` does). After `prereqs platform`, change the issuer in
  `bootstrap/stack-secrets/overlays/iam-admin/login.yaml` and add
  `IAM_ADMIN_LOGIN_ALLOW_INSECURE_IDP` to its `secretEnv` (from a Secret holding `true`). The
  device login's browser steps are those of `driveDeviceVerifyFlow` in
  `e2e/cli_device_login_flow_test.go`.

## What is verified

| Item | How |
|---|---|
| Vultr VMs, firewall groups, DNS | 2026-12-10: `tofu validate` and `tofu test` with mocked providers (`tests/`): the five-cluster layout, the rules of each role, s3 and nats on the dedicated clusters (and on the Platform without them), the bare node, no IPv6, nothing billed beyond the VM, no secret in `user_data`. Not applied on that date; applied in the windows below |
| The separated layout on Vultr VMs | 2026-12-11 (Phase 1c, two nodes) and two windows on 2026-12-12 with up to five clusters. What passed, what failed and what stayed unchecked: the [checklist](../../../docs/todo/vultr-multicluster-test-env-implementation-todo.md) |
| `isolate_platform` | 2026-11-28: `tofu test` with mocked providers (which rules remain). Applied to OCI the same day: new connections are refused, established ones keep passing. On Vultr only the removal of a rule was measured (Phase 1c, 2026-12-11): established connections stay |
| The three clusters on OCI (Phase 5) | 2026-11-28: the order of a full run, tenant workloads on `w1` (amd64) and `w2` (arm64), the isolation check on both, the Platform outage (TST-03), `tofu destroy` and an API check that nothing is left. Results and what stayed unchecked: the [checklist](../../../docs/todo/multicluster-cloud-test-env-implementation-todo.md)'s Phase 5 record |
| `isolation-values` and the check chart | 2026-11-28: Go tests (the expected results; the in-cluster names against the rendered charts). On the Kind stack (Cilium, gVisor), the generated file without the targets that exist only on OCI (Platform node, public names) and with the Kind node's address as the node's private one: every probe passed, the own Function 200 and another Environment's 403 through the gateway Service's port 80. The same file with the chart example's earlier `:9082` failed both HTTP probes (that run had no `alertmanager`, `workload-auth`, `traefik-metrics` or Traefik 8002 probe yet). A second run with them passed too. With the roles swapped, each peer was open from its own Namespace and closed from the other; that run's own Function answered 404, its Environment being suspended. The Kubernetes API, Prometheus, VictoriaLogs, `alertmanager`, Traefik's 8002 and the node's 6443 and 10250 answered a Pod in `default`; `traefik-internal`, `traefik-metrics` and `workload-auth` did not, and answered through `port-forward`. The metadata address says nothing on Kind |
| Release lists and helmfiles | Go tests, `helmfile list` |
| `lib.sh` renderers | Go tests against `project.ParseClusters`, the charts' values and the real Traefik chart |
| `wire.sh` `trust`, `values`, `secrets`, `mtls`, each run twice | 2026-11-25 on two k3s v1.37.0 containers (Platform and one workload) with cert-manager: a Platform token authenticates on the workload apiserver as `platform:system:serviceaccount:...`, a wrong audience gets 401, the `kube-clusters` kubeconfig works, the delivered certificates verify against the delivered CAs. The `monitoring` Namespace step of `mtls` was added afterwards and has only the Go test of its value |
| Per-cluster audiences (ADR-0147) | 2026-11-29: Go tests run `step_trust` and `step_secrets` with stubbed nodes, and render the nine charts. Not rehearsed on k3s or OCI. The rehearsal above used one shared audience |
| k3s anonymous auth | Same rehearsal: with the ClusterRoleBinding but without `anonymous-auth=true`, the JWKS answers 401; with it, 200 (and listing Secrets 403) |
| TLS clients | Go tests against TLS servers with a private CA |
| `tofu plan` against the real APIs | 2026-11-25, read-only, with placeholder SSH key, email and admin CIDR: 49 resources to add. Both shapes resolve to a `Canonical-Ubuntu-24.04` image (A1: the aarch64 one) |
| Rendered cloud-init (Platform, Platform with a staging ACME directory, workload) | 2026-11-25: the YAML and the embedded manifests parse, the bootstrap script passes `sh -n` and `dash -n` (syntax only); the largest user data is 10.9 kB in base64 (OCI limits instance metadata to 32,000 bytes in total) |
| gVisor and Caddy downloads | 2026-11-25: the gVisor tarball URLs for x86_64 and aarch64 answer 200; Caddy 2.11.9's checksum list holds SHA-512 sums for both architectures. The download-and-install steps ran on arm64 (Phase 4), not on amd64 |
| cloud-init's Caddyfile | 2026-11-26: the template's block rendered with and without `caddy_acme_ca` (sample host names) passes `caddy validate` of Caddy 2.11.9 (it only warns that the file is not formatted) |
| Shared values | Go tests render every release of the Platform and one workload with `helm template`, and reject Kind-only settings |
| CLI → Caddy → Traefik | 2026-11-26: Caddy 2.11.9 (`caddy validate` passed on the test's Caddyfile) in front of the Kind dev Traefik; unary calls and error statuses over `https://` behaved as over plaintext. This was not the cloud-init Caddyfile on a node |
| Rate limits behind Caddy | 2026-11-26 on a disposable one-node Kind cluster: the real Traefik chart with the Platform's values (plus Kind's Pod range in `trustedIPs`), Caddy 2.11.9 in the node's network with the cloud-init site block (`reverse_proxy 127.0.0.1:8000`) and its own CA instead of ACME. While one client flooded the login route, another's 4 requests per second were refused 20/20 with `webClientIPDepth: 0` and passed 20/20 with 1, also when it forged the first one's address in `X-Forwarded-For`. With Caddy's address missing from `trustedIPs` they were refused 20/20 again. Traefik saw the Pod network's gateway as Caddy's address |
| Server streaming through Caddy | Same cluster: a stand-in backend sending one chunk a second behind a web route; HTTP/1.1 and HTTP/2 clients received each about a second apart. Not a real Connect service, and no long idle stream (see `notification watch` below) |
| `notification watch` through Caddy | 2026-11-26: Caddy 2.11.9 on the workstation with the cloud-init site block (`reverse_proxy 127.0.0.1:8000`) and its own CA, in front of the Kind dev Traefik (through its port-forward). The CLI's real Connect stream, run through Caddy and directly at once: three notifications sent 5 s apart arrived one by one within about 0.3 s of each send on both; after 6 minutes with no notification both were still open and the next one arrived. Not the node's Caddy, and no longer idle than that |
| `wire.sh prereqs platform`, then the Platform helmfile | 2026-11-26 on a fresh single-node Kind cluster with 3-day-old local images: 47 releases installed, only `zot` not Ready (it waits for the bootstrap). Through Traefik: Hydra discovery, JWKS, token and authorization endpoints, the device login config and the Console. `nats.<domain>` resolved in-cluster to the NATS Service and its certificate verified by that name |
| `wire.sh mtls` and `prereqs w1`, then the workload helmfile | 2026-11-26 on a fresh single-node Kind cluster with images built that day as `registry.test/minerva/*:rehearsal`: all 16 releases installed and every Pod became Ready; `mtls` and `prereqs` also passed a second run. It found that `prereqs` did not create `monitoring/alertmanager-webhook`, so the helmfile stopped at `prometheus` (fixed, and a Go test now compares the Secrets the workload Pods require with what the charts and `wire.sh` create). Without a Platform, only `workload-auth` logged an error (it cannot resolve Hydra for the JWKS); Traefik logged at startup that the TLS options of the unpublished `workload` entryPoint are unknown. No controller was given an object to reconcile |
| `registry-auth` | 2026-11-27 on a `rancher/k3s:v1.37.0-k3s1` container (containerd 2.3.4, amd64) with a TLS `registry:2` that requires a password, standing in for `ghcr.io` under the name `ghcr.test`; `wire.sh` ran with a `docker exec` shim for SSH. Before it, a Pod's pull failed (`pull access denied`). After it, pulls succeeded (the registry answered 401, then 200 to the retry with credentials), and an image from Docker Hub was still pulled. A second run did not restart k3s; both files were mode 0600 and the token was in no output or SSH command line. containerd warns at start that `configs` is deprecated (it is what k3s generates from `registries.yaml`). Not tried against `ghcr.io` or on arm64 |
| `registry-auth` against `ghcr.io` | 2026-11-27: `function-invoker`, pushed for linux/amd64 and linux/arm64 to a private package (an anonymous pull got 401), on `rancher/k3s:v1.37.0-k3s1` containers (amd64). A node without the credentials failed (`failed to fetch anonymous token ... 401`); one set up by `wire.sh` with the read-only token pulled the image, which started. A second run did not restart k3s, the token was in no output or SSH command line, and Docker Hub still pulled. The negative control was a second container, not the same one. Not tried on an arm64 node |
| First boot of one A1 node (2 OCPU / 12 GB, arm64) as a workload cluster | 2026-11-26, `tofu apply` (15 resources): cloud-init ended `done` without errors about 80 s after SSH answered. k3s v1.37.0 and Cilium 1.20.2 became Ready; the node was still NotReady when cloud-init finished (`wire.sh kubeconfigs` now waits). A `gvisor` Pod ran (`4.19.0-gvisor` aarch64) and reached cluster DNS, a ClusterIP and the internet; 60 lookups each from gVisor and runc Pods all succeeded. After a reboot the image's `INPUT`/`FORWARD` reject rules stayed away and the cluster came back |
| Firewall, API access | Same node, from the admin address: 22 and 6443 open; 80 and 443 refused (admitted, nothing listening); 10250, 4240, 2379, 8000 and 8472 dropped. Not probed from another source. The kubeconfig works through `api-<id>.<domain>`; anonymous callers get the discovery document and JWKS and 403 on Secrets and Namespaces; secrets encryption is enabled |
| Our arm64 images | Same node, built locally and imported with `k3s ctr`: `project-admin` ran under runc and gVisor and exited with its own missing-configuration error; `web-console` served `/` with 200 under gVisor |
| `pull-credentials` | Same node, through `wire.sh` with stand-in outputs, twice (the second run changed nothing). k3s started the kubelet with the provider's paths. With `registry.<domain>` mirrored to a stub registry on the node, a Pod's pull sent user `project-agent-token` and a token with audience `minerva-registry-pull` and the Pod's ServiceAccount as subject. No real registry accepted it |
| First boot as the Platform, Caddy | 2026-11-26, the same free-tier node recreated as `platform` with Let's Encrypt's staging directory: cloud-init `done` without errors, Caddy 2.11.9 (arm64, checksum verified) active, `caddy validate` passed, certificates for all five web names; 80 redirects to 443 |
| Caddy → Traefik on k3s and Cilium | Same node, only the Platform's Traefik release (rendered by `wire.sh`'s renderers) with an echo backend as `hydra-public`: Caddy reached the hostPort on `127.0.0.1:8000`; Traefik saw it as the `cilium_host` address (inside `trustedIPs`), kept `X-Forwarded-Proto: https`, and the client's address was the rightmost `X-Forwarded-For` entry it received (a forged one was dropped). 8002 and 4222 listened. Rate limits themselves were not measured here |
| Two-node wiring, `registry-auth` on a whole installation | 2026-11-27, two k3s v1.37.0 containers (amd64, flannel) set up as under Rehearsing above: `trust`, `registry-auth` with the real read-only token, `values`, `secrets`, `mtls`, `prereqs` and `pull-credentials` through `wire.sh`. `kubeconfigs` and `pre-helm` were not run |
| DNS-01 against Cloudflare | Same run, Let's Encrypt staging: the tenant NATS certificate (Platform) and the `*.w1.apps` wildcard (w1) were issued in the real zone. No `_acme-challenge` record remained afterwards. No renewal, and not the production directory |
| Both helmfiles with the pushed images | Same run, tag `0.1.0` from `ghcr.io`: the Platform installed 48 releases and w1 18; after the bootstrap every Pod of both was Ready. The Platform needed a second `helmfile sync` after the policy controller above was disabled, which also showed that a sync recovers from a failed first install of `iam-admin` |
| `bootstrap` / `apply-bootstrap` | Same run, signed in by the device flow through the stand-in provider. It found two bugs (below). With the fixes: a rerun completed through the permission catalogs, and a run that rotated three client secrets restarted the Deployments the Platform has and skipped the three it has not |
| Platform's Traefik NetworkPolicy | 2026-11-27, rendered with the OCI layers (the two-node run enforced none): `workload` and `tenantnats` admit any source, as `networkPolicy.workloadFrom` is empty, so the OCI NSGs are what restricts them |
| arm64 images of the workload releases | 2026-11-27: the 15 images found in the rendered releases of `releases-workload.tsv` each have an arm64 manifest. cert-manager, Knative and images that are only named in settings were not checked |
| Workload entryPoint (8002) | Same run, from a w1 Pod with the credentials the bootstrap delivered, after the TLSStore fix: all five names verify against `platform-ca`; Hydra issued a token and served the JWKS; `RegistryService/DeleteTag` answered 401 without and 403 with it (an empty request); `AuditIngestService` was reached (415 to a JSON probe); `iam-authz` refused a client without a certificate and accepted the one `mtls` delivered. No controller had an object to reconcile |
| Trigger dispatcher on a workload cluster | 2026-11-28, the Kind multi-cluster stack (`minerva-dev` and `minerva-dev-wl2`), not these wire scripts: `stack.sh workload` installed the `function` release as the dispatcher alone, and `bootstrap.sh` gave it its own client. It listed Topics and Subscriptions and minted a credential through the new 8002 route (404 before the Platform's Traefik had it), and two published messages reached a Function on that cluster as CloudEvents (`delivered` 2). Cold starts made the first attempts of both answer 504 (`activator request timeout`) before a redelivery succeeded. Kind replaced these: plaintext on 8002, and a temporary Service on wl2 forwarding the tenant NATS's in-cluster name to a NodePort. So the private CA (`platformCA`) and the TLS-first connection are covered by Go tests only |

The Platform rehearsal replaced these: a self-signed issuer for DNS-01, a fake Cloudflare token and login
provider, a patched Corefile (Kind has no `coredns-custom`), stub Cilium CRDs for `workload-rbac`,
and workload clusters that did not exist. On a fresh install `storage-controller` starts before
`paas-crds` and logs an error until the CRDs exist; it then starts its workers. Public TLS, Caddy and k3s were not part of it.

The workload rehearsal replaced these: a self-signed issuer for DNS-01, an unreachable ACME
directory for the custom domain issuer, a fake Cloudflare token, stub Cilium CRDs, and the same
cluster standing in as the Platform for `mtls`. Its network (kindnet) enforced no Cilium policy.

The two-node run of 2026-11-27 found these, which no render test or Ready Pod had shown:

- `prereqs` stopped without a message on a checkout without a `.env` (fixed, `stack.sh`).
- `bootstrap` stopped restarting `build-controller`, which the Platform does not run (fixed,
  `bootstrap.sh`).
- Port 8002 served Traefik's built-in certificate, so no workload cluster could have reached the
  Platform: the default `TLSStore` named the tenant wildcard, which the Platform has not (fixed,
  the Platform's `apps.defaultCertificateSecret` is empty).

**Not verified before Phase 5** (the 2026-11-28 run's results are in the checklist; this list is
what the earlier rehearsals did not cover): on OCI or any amd64 VM, cloud-init, gVisor and Caddy; the NSG peer rules and
`wire.sh` over SSH between real nodes; `wire.sh kubeconfigs` as a command (its commands were run by
hand); Cilium under a whole helmfile (including whether a migration Job that connects at once is
admitted); a pull from the real registry (zot); a pull from `ghcr.io` on an arm64 node; the workload
helmfile on arm64 (`w2`); the Google
login; any tenant workload; rate limits on the real node; and a Connect stream through the node's
own Caddy (checked only with a local Caddy, above).

A workload apiserver reads the Platform's discovery document by name, but then follows its
`jwks_uri`, which on Vultr is the Platform's public address (`https://<ip>:6443/openid/v1/jwks`,
k3s picks it as the node IP; Phase 1c). The firewall group admits the peers' public addresses to 6443.
A workload apiserver following it was not tried.
| The separated layout on four Kind clusters, up to the helmfiles | 2026-12-10: `values`, `secrets`, `mtls`, `prereqs` for each role and every `helmfile sync` (Platform 49 releases, Storage 4, NATS 4, `w1` 14), with the locally built images; only `zot` waited (for `bootstrap`). The operator's Secrets split as intended. `wire.sh evidence` then collected all four clusters. Stood in: a self-signed CA for DNS-01, `trust` done the Kind way, a `local-path` StorageClass, and **no `egressPortLimits` on `w1`** (Kind's node addresses are private, which the orchestrator always denies). Not run: `kubeconfigs`, `registry-auth`, `pull-credentials`, `bootstrap`, TLS to `s3.`/`nats.`, Cilium |
| The separated layout on four k3s containers, through `bootstrap` | 2026-12-11, four `rancher/k3s:v1.37.0-k3s1` containers (flannel) with locally built images (2026-12-08): `kubeconfigs`, `trust`, `values`, `secrets`, `mtls`, `prereqs` for each role, `pull-credentials`, every `helmfile sync` and `bootstrap`. After it every Pod was Ready. In the Platform's Deployment logs, three minutes after, only `pubsub-admin` had an x509 error (`nats.`); no S3 traffic was exercised. Stood in: a local CA for DNS-01 and, in `storage-admin` and `zot`, as a trusted root; an OIDC issuer for the login; Caddy with `local_certs`; stub Cilium CRDs; empty `egressPortLimits` on `w1`. Not run: `registry-auth` (no read token), TLS from a public CA, Cilium, real SSH and cloud-init. It found that `bootstrap` set `w1` ACTIVE by itself, before the operator's check and while `w1` still held placeholder clients; it now leaves the cluster STANDBY (fixed with a Go test, not rehearsed again) |

## Check at the first boot (Phase 1c and 5)

On OCI's arm64 node (Phase 4 there), items 1 to 3 passed, 4 passed for the ports sampled, 6 passed
with an echo backend in Hydra's place, and of 9 only the kubelet's side (a stub registry). The two
windows of 2026-12-12 then ran whole installations on Vultr; what they checked is recorded in the
checklist. The small check window (Phase 1c, 2026-12-11) passed 1 to 3
on two amd64 nodes (2 as far as a gVisor Pod running) and answered 5: traffic to a public address arrives from the peer's public one,
traffic to a VPC address from its VPC one. The firewall group does not filter the VPC, `ubuntu` logs
in and root does not, and `169.254.169.254` answers on the node and in a gVisor Pod that no
NetworkPolicy covers.

1. `cloud-init status --long`, `/var/log/cloud-init-output.log`.
2. The gVisor containerd drop-in (`config-v3.toml.tmpl`, plugin path `io.containerd.cri.v1.runtime`):
   a Pod with `runtimeClassName: gvisor` starts.
3. Cilium installs through k3s' HelmChart controller; the node is Ready.
4. The host firewall: 22 and 6443 answer from `admin_cidrs`, and nothing else is open.
5. Which address a node sees for a peer's traffic to its public IP (public or private rule).
6. Traefik's host ports with Cilium, including Caddy to `127.0.0.1:8000`; which source address
   Traefik sees from Caddy (`forwardedHeaders.trustedIPs`), and that Hydra sees `https`.
7. Rate limits on the web entryPoint count the address Caddy appends to `X-Forwarded-For`
   (`webClientIPDepth: 1`). Check Traefik's access log: the peer address must be inside
   `forwardedHeaders.trustedIPs`, or every client shares one bucket again.
8. A server-streaming call through Caddy delivers messages as they happen, e.g.
   `minerva notification watch` while publishing a notification.
9. `pull-credentials`: after the k3s restart the kubelet loads the provider, and a tenant Pod pulls
   from `registry.<domain>`.

Then run the end-to-end checks listed under Phase 5 of the
[checklist](../../../docs/todo/multicluster-cloud-test-env-implementation-todo.md).

After the verification run, check with the API that no instance, reserved IP, VPC, firewall group or
block storage is left (`GET /v2/instances`, `/v2/reserved-ips`, `/v2/vpcs`, `/v2/firewalls`,
`/v2/blocks`; each must be empty). Vultr has no budget alert, so check
the billed amount in the console. Revoke the Cloudflare
token and both GitHub tokens, remove `~/.config/minerva/ghcr-pull.token`, and
`docker logout ghcr.io`.

## Gaps

- Client certificates and CA copies in the workload clusters do not update themselves
  (`deploy/cluster/cert-manager/README.md`).
- The initial images come from `ghcr.io` (zot is on the Platform and not up yet), privately. The
  nodes' one token is shared by every Pod on them (Credentials above), which is not a way to run
  this for real tenants. All 35 were pushed on 2026-11-27 (tag `0.1.0`, built from commit `f25266f2`,
  linux/amd64 and linux/arm64; anonymous pulls are refused). `function-trigger-dispatcher` was
  pushed again on 2026-11-28 from commit `f4455985`, over the same tag. `orchestrator` was pushed again on 2026-11-28
  from commit `f4cbcbc2` (`config.egressPortLimits`; an older one ignores it). Push again after
  changing code.
- The custom domain probe `routing-probe.apps.<domain>` has an A record for every workload node,
  because routing-admin takes one apps domain for the whole installation (ADR-0104 puts the probe
  in the cluster's own apps domain). So verify custom domains with subdomains only: the check also
  passes a subdomain that points at the other cluster, and for an apex the owner is told to publish
  every node's address. The record was created in Phase 4 (one node); no custom domain has been
  checked against it.
- Of a workload cluster, only Traefik sends traces (to `otlp.<domain>:8002`, ADR-0131). Its
  controllers send none on purpose: their telemetry stays in the cluster (ADR-0099 section 3), and
  this installation runs no collector there.
- The workload clusters' `function-trigger-dispatcher` has not run here or against a TLS workload
  entryPoint: its delivery was checked on Kind, where that entryPoint and the tenant NATS are
  plaintext (below). `pubsub-admin` and the dispatcher verify the NATS certificate with the system
  roots, so PubSub triggers need the production ACME directory, not staging.
- CI has not run these jobs on GitHub.
