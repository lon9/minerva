#!/usr/bin/env bash
# Prints what wire.sh reads as MINERVA_MC_OUTPUTS: `tofu output -json`, and the addresses each load
# balancer connects to the nodes from, which only Vultr's API knows.
#
#   outputs.sh >"$MINERVA_MC_STATE/outputs.json"      (VULTR_API_KEY; after `tofu apply`)
#
# Run it again whenever a node or a load balancer was replaced. Before relying on it, compare it with what
# arrives at a node (README, "The load balancers' addresses").
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")"
die() { printf 'outputs.sh: %s\n' "$*" >&2; exit 1; }
: "${VULTR_API_KEY:?set VULTR_API_KEY}"

out=$(tofu output -json) || die "tofu output failed: apply first"
servers=$(jq -ce '[.servers.value[].private_ip] | select(length > 0 and all(. != ""))' <<<"$out") ||
  die "a server has no private address yet: run tofu refresh"

# sources NAME: the /32s of one load balancer. A wider or a node's address would let a tenant choose the
# address it is counted by, so anything unexpected stops here.
sources() {
  local id body found
  id=$(jq -er --arg name "$1" '.load_balancer_ids.value[$name]' <<<"$out") || die "no load balancer $1"
  # On stdin, so that the key is in no process list.
  body=$(printf 'header = "Authorization: Bearer %s"\n' "$VULTR_API_KEY" |
    curl -fsS --max-time 30 --config - "https://api.vultr.com/v2/load-balancers/$id") || die "$1: the API did not answer"
  found=$(jq -ce --argjson servers "$servers" '
    [.. | objects | .node_ips? | objects | .private? | .. | strings | select(test("^[0-9]+([.][0-9]+){3}$"))] | unique
    | select(length > 0 and all(startswith("10.0.0.")) and (. - $servers) == .) | map(. + "/32")' <<<"$body") ||
    die "$1: no usable node_ips.private in the API's answer (is it active yet?). Look at it, and write load_balancers by hand if its form changed"
  printf '%s' "$found"
}

management=$(sources management)
tenant=$(sources tenant)
jq --argjson management "$management" --argjson tenant "$tenant" \
  '. + {load_balancers: {value: {management: $management, tenant: $tenant}}}' <<<"$out"
