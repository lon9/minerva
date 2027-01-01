# Phase 1c: the small check window (STARTS BILLING)

Answers the questions of Phase 1c in
[the checklist](../../../../docs/todo/vultr-multicluster-test-env-implementation-todo.md) before
the main window. **Run on 2026-12-11**; the results are in the checklist. Seen on that run: one
`apply` needed a retry (a plan briefly unavailable), `destroy` needed a second pass for the reserved
IP, the API's `power_status` stays `running` after a shutdown inside the guest, and the firewall API
returns no rule counts (count `GET /v2/firewalls/<id>/rules`).

Do not debug inside the window. When a check fails, save its output and go on.

## Before (free)

1. Vultr account verified, payment method set. Note the account's instance and reserved IP limits.
2. An API key, with the workstation's public IP on its access list.
3. A Cloudflare zone and a token with Zone > DNS > Edit on it.
4. In `deploy/infra/vultr`:

   ```sh
   cp terraform.tfvars.example terraform.tfvars          # fill in
   cp phase1c/phase1c.tfvars.example phase1c/phase1c.tfvars
   export VULTR_API_KEY=$(cat ~/.config/minerva/vultr.token)
   export CLOUDFLARE_API_TOKEN=$(cat ~/.config/minerva/cloudflare.token)
   tofu init && tofu plan -var-file=phase1c/phase1c.tfvars
   ```

## Create

```sh
tofu apply -var-file=phase1c/phase1c.tfvars
E=~/.local/state/minerva/vultr-mc/phase1c; mkdir -p "$E"; chmod 700 "$E"
tofu output -json >"$E/outputs.json"
P=$(jq -r .nodes.value.platform.ip "$E/outputs.json");  PV=$(jq -r .nodes.value.platform.private_ip "$E/outputs.json")
W=$(jq -r .nodes.value.w1.ip "$E/outputs.json");        WV=$(jq -r .nodes.value.w1.private_ip "$E/outputs.json")
S=$(jq -r .nodes.value.snap.ip "$E/outputs.json")
api() { curl -sS -H @<(printf 'Authorization: Bearer %s\n' "$VULTR_API_KEY") -H 'Content-Type: application/json' "$@"; }
V=https://api.vultr.com/v2
```

## Checks

Save each output under `$E`. Platform and w1 are `ubuntu@$P` and `ubuntu@$W`.

| # | Question | Command | Expected / what it decides |
|---|---|---|---|
| 1 | cloud-init to the end (k3s, Cilium, gVisor, Caddy) | `cloud-init status --wait --long` on both; `kubectl get nodes`; `systemctl is-active caddy` on the Platform | `done`, `Ready`, `active`. 15 minutes at most |
| 2 | `user_data` arrives whole | `sudo wc -c /var/lib/cloud/instance/user-data.txt` on both | Platform about 10.7KB, w1 about 8.6KB |
| 3 | Login | `ssh ubuntu@$P true`; `ssh root@$P true` | ubuntu passes, root is refused |
| 4 | VPC address | `echo "$PV $WV"`; `ip -4 addr` on both | In the outputs and on an interface. If empty: `api $V/instances/<id>/vpcs` |
| 5 | Node address k3s and Cilium pick; IPv6 | `kubectl get nodes -o wide`; `curl -sk https://localhost:6443/.well-known/openid-configuration` on the Platform; `ip -6 addr show scope global` | Record InternalIP and `jwks_uri`. No global IPv6 |
| 6 | Source address the node sees | Platform: `nc -lv 8002`. w1: `echo \| nc -w 3 $P 8002`, restart the listener, `echo \| nc -w 3 $PV 8002` | Record both. Decides the public/VPC rules |
| 7 | 6443, 10250, 8472/udp inside the VPC | w1: `nc -zv -w 3 $PV 6443`, `nc -zv -w 3 $PV 10250`. Platform: `sudo timeout 20 tcpdump -ni any udp port 8472`; w1: `echo x \| nc -u -w 1 $PV 8472` | All arrive |
| 8 | **Firewall group inside the VPC** (8081 has no rule) | Platform: `nc -lkv 8081`. w1: `nc -zv -w 5 $P 8081` (control), `nc -zv -w 5 $PV 8081` | Public must fail. VPC connecting means the groups do not filter the VPC |
| 9 | Cilium hostPort source address | w1: `kubectl apply -f probes.yaml`. Platform: `curl -s http://$W:443/clientip` and `http://$WV:443/clientip`; the same from the workstation with `$W` | The Platform's and the workstation's own addresses, not a node-internal one |
| 10 | Metadata from the node and from gVisor | w1: `curl -s -m 5 -o /dev/null -w '%{http_code}\n' http://169.254.169.254/v1.json`; `kubectl logs metadata` | Record both |
| 11 | Rule limit | `api $V/firewalls \| jq '.firewall_groups[] \| {description, rule_count, max_rule_count}'` | Platform needs about 15 in the main layout |
| 12 | Established connections after a rule is removed | below | Decides `isolate_platform` (TST-03) |

Check 12:

```sh
G=$(api $V/firewalls | jq -r '.firewall_groups[] | select(.description == "minerva-platform") | .id')
R=$(api -X POST $V/firewalls/$G/rules -d "$(jq -nc --arg ip "$W" '{ip_type:"v4",protocol:"tcp",subnet:$ip,subnet_size:32,port:"8083"}')" | jq -r .firewall_rule.id)
# Platform: nc -lk 8083
# w1:       (while :; do date; sleep 2; done) | nc $P 8083      <- leave both running
api -X DELETE $V/firewalls/$G/rules/$R
# Lines still arriving after 2 minutes: established connections survive. Then check that a new
# connection is refused (nc -zv -w 5 $P 8083), or the removal had not taken effect.
```

## Worker snapshot

1. On the bare VM (`ssh ubuntu@$S`): `sudo cloud-init clean --logs --machine-id && sudo shutdown -h now`.
2. Take it and wait for `complete`:

   ```sh
   SNAP=$(api "$V/instances?label=minerva-snap" | jq -r '.instances[0].id')
   ID=$(api -X POST $V/snapshots -d "$(jq -nc --arg i "$SNAP" '{instance_id:$i,description:"minerva-worker"}')" | jq -r .snapshot.id)
   api $V/snapshots/$ID | jq -r .snapshot.status
   ```

3. Remove `snap` from `phase1c/phase1c.tfvars` and `tofu apply -var-file=phase1c/phase1c.tfvars`.
4. Boot from it as CAPVULTR does: **IPv6 on and no firewall group**.

   ```sh
   VPC=$(api $V/vpcs | jq -r '.vpcs[] | select(.description == "minerva-test") | .id')
   KEY=$(api $V/ssh-keys | jq -r '.ssh_keys[] | select(.name == "minerva-test") | .id')
   python3 phase1c/user_data.py autoscaling/workers.yaml.tmpl >"$E/worker-user-data.yaml"
   T=$(api -X POST $V/instances -d "$(jq -nc --arg s "$ID" --arg v "$VPC" --arg k "$KEY" \
     --arg u "$(base64 -w0 "$E/worker-user-data.yaml")" \
     '{region:"nrt",plan:"vc2-1c-2gb",snapshot_id:$s,attach_vpc:[$v],sshkey_id:[$k],enable_ipv6:true,label:"minerva-snaptest",user_data:$u}')" | jq -r .instance.id)
   TIP=$(api $V/instances/$T | jq -r .instance.main_ip)   # repeat until it is not 0.0.0.0
   ```

5. On it (`ssh ubuntu@$TIP`), expect:
   - `cloud-init status --wait --long` is `done` (cloud-init ran again)
   - `curl -s http://169.254.169.254/v1.json` has `instance-v2-id`, and
     `/etc/rancher/k3s/config.yaml.d/90-provider-id.yaml` holds it
   - `runsc --version` answers; `ip -6 addr show scope global` is empty
6. Attach a group without a reboot: note `cat /proc/sys/kernel/random/boot_id`, then
   `api -X PATCH $V/instances/$T -d "$(jq -nc --arg g "$G" '{firewall_group_id:$g}')"`. The boot id
   stays, and `nc -zv -w 5 $TIP 22` from w1 now fails (the Platform group admits 22 from the admin only).
7. `api -X DELETE $V/instances/$T` (Tofu does not know this VM).

## Destroy

```sh
tofu destroy -var-file=phase1c/phase1c.tfvars
for r in instances reserved-ips vpcs firewalls blocks; do echo "== $r"; api $V/$r | jq -c 'del(.meta)'; done
api $V/snapshots | jq '.snapshots[] | {id, description, size}'
```

Everything is empty except **one snapshot**, kept for the Cluster Autoscaler step of the main
window (billed per GB per month; delete it after that). Check that the DNS records are gone.

Cost while up: about $0.07 an hour for platform, w1 and one of snap or the test VM (hourly prices in the
checklist; the reserved IP's price is not confirmed).
