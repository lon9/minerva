# The first release's production layout on Vultr

Three nodes in one VPC and two load balancers: the servers that
[production-install.md](../../../docs/guides/production-install.md) starts from. It exists to follow that guide on real
machines once. The window's script, pass criteria and cost are in
[first-release-window-plan.md](../../../docs/todo/first-release-window-plan.md). **Nothing here has been applied yet.**

| What | Detail |
|---|---|
| `n1`, `n2`, `n3` | `vhp-8c-16gb-intel` (NVMe), Ubuntu 24.04. cloud-init makes the login user, turns `ufw` and `multipathd` off and waits for the VPC address. No k3s: `wire.sh install-servers` installs it |
| Firewall group | 22 and 6443 from `admin_cidrs`. Nothing else reaches a node's public side |
| Management load balancer | 443, TLS ends here, to the nodes' 8000 over the VPC |
| Tenant load balancer | 443 and 80 as TCP with the PROXY protocol, over the VPC |
| DNS (Cloudflare) | the management names, `*.apps.<domain>`, and `api-platform.<domain>` at `n1` |
| `outside` (only with `outside = true`) | `vc2-2c-4gb`, not in the VPC, `backup.<domain>`. 22 from `admin_cidrs`, 443 from them and from each node. See "The server outside the cluster" |

`make cloud-test-check` runs the offline tests. The Tofu state is this directory's own and holds the certificate's private key.
It is git-ignored; delete it after the environment.

## Certificate

The management load balancer needs its certificate before it exists, so it is made on the workstation with DNS-01. The token needs
Zone:Read and DNS:Edit on the zone. Run on 2026-12-25, without `--email`: lego then registers the account with no contact address.

```sh
export MINERVA_MC_STATE=~/.local/state/minerva/vultr-ha
umask 077; mkdir -p "$MINERVA_MC_STATE/tls"
D=<platform_domain>
CLOUDFLARE_DNS_API_TOKEN=$(cat ~/.config/minerva/cloudflare.token) docker run --rm -u "$(id -u):$(id -g)" \
  -e CLOUDFLARE_DNS_API_TOKEN -v "$MINERVA_MC_STATE/tls:/tls" goacme/lego:v5.10.3 run --path /tls --cert.name management \
  --accept-tos --dns cloudflare --key-type EC256 \
  -d "console.$D" -d "api.$D" -d "hydra.$D" -d "registry.$D" -d "mcp.$D" -d "s3.$D"
```

Point `management_cert_file` and `management_key_file` at the `.crt` (leaf and chain) and `.key` it wrote under `tls/certificates/`. Try it with
`--server letsencrypt-staging` and another `--path` first: production limits how often the same names are issued. It is not renewed by
itself; for an installation that stays, renew it and apply again before it expires (90 days).

With `outside = true`, make a second one the same way, with `--cert.name outside` and only `-d "backup.$D"`. The management key has no
business on that server.

## Order

```sh
export VULTR_API_KEY=$(cat ~/.config/minerva/vultr.token) CLOUDFLARE_API_TOKEN=$(cat ~/.config/minerva/cloudflare.token)
curl -sH "Authorization: Bearer $VULTR_API_KEY" https://api.vultr.com/v2/regions/nrt/availability |
  jq '.available_plans | map(select(. == "vhp-8c-16gb-intel" or . == "vc2-2c-4gb"))'   # both, or change `plan`: a plan does not see what is sold out
make ha-test-plan
make ha-test-up                                                 # STARTS BILLING, also while a node is stopped
# "Content for A record must be a valid IPv4 address": Vultr had not given a load balancer its address yet. Run it again.
export MINERVA_MC_STATE=~/.local/state/minerva/vultr-ha MINERVA_MC_OUTPUTS=$MINERVA_MC_STATE/outputs.json
deploy/infra/vultr-ha/outputs.sh >"$MINERVA_MC_OUTPUTS"
# on each node: cloud-init status --wait
```

Then production-install.md from 4.1.

## The server outside the cluster

A real installation keeps its backups and its monitor with other providers (production-install.md 4.3, 4.7). `outside = true` replaces
both in a rehearsal: one server with SeaweedFS (three versioned buckets with object lock, one key for each, the replica's unable to
delete) and Gatus, behind HTTPS.

```sh
export ALERTMANAGER_WEBHOOK_URL=<the Discord webhook the alerts go to>
deploy/infra/vultr-ha/outside/install.sh                        # after outputs.sh; prints what wire.sh needs
```

Gatus says in Discord when the heartbeat of the Platform's Alertmanager stops for 15 minutes, or when the console does not answer three
times in a row. It does so too before the Platform is up. Its page is not published; look at its log, or tunnel to it over SSH.
The rehearsal of 2026-12-25 ran these containers on one machine: the keys' limits, an encrypted rclone copy, and the chart's own
Alertmanager configuration. Not run yet on Vultr.

What it cannot show: how Amazon S3 answers, and what happens when Vultr or the account is gone, for it goes with them.

## The load balancers' addresses

Traefik believes what the load balancers say about the client's address, and only them. `outputs.sh` reads their VPC addresses from
Vultr's API (`node_ips.private`). Compare them with what arrives. Health checks start as soon as the nodes exist, so this needs no
Traefik:

```sh
sudo timeout 30 tcpdump -nni any 'tcp[tcpflags] & tcp-syn != 0 and (dst port 8000 or dst port 443)'   # on a node
```

8000 must be reached from the management addresses, 443 from the tenant ones, and nothing else. If they differ, write what arrived into
`load_balancers` of the outputs file. Never the VPC's range: Pod traffic leaves with a node's address, and `wire.sh values` refuses it.
A replaced load balancer may connect from another address: run this again and render the values again.

## A replaced node

After a "Reinstall" (or a new instance) the Tofu state still has the old addresses, and `outputs.sh` prints what the state has:

```sh
(cd deploy/infra/vultr-ha && tofu apply -refresh-only)          # changes the state only; look at the addresses it shows
make ha-test-plan                                               # DNS records, and with `outside` the firewall rules of 443; nothing else
make ha-test-up                                                 # before a restore: until then `outside` refuses the new address
deploy/infra/vultr-ha/outputs.sh >"$MINERVA_MC_OUTPUTS"
```

`api-platform.<domain>` is one of the records and always names the first server. While that one is being replaced, point the record at
another server by hand; the next apply puts it back. Then production-install.md 6.1, or the runbook's 3B when all three were lost.
Not run yet.

## Destroy

`make ha-test-down`, then check with the API that `/v2/instances`, `/v2/load-balancers`, `/v2/vpcs`, `/v2/firewalls`, `/v2/blocks` and
`/v2/reserved-ips` list nothing of `minerva-ha`, and that no record is left under the domain. The VPC may be refused for some minutes
after its load balancers are gone: run it again.
