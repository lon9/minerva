#!/usr/bin/env bash
# Lets the autoscaled workers of a cluster and its server reach each other, once:
#   FIREWALL_GROUP_ID=<workload group> SERVER_IP=<server's public IPv4> VULTR_API_KEY=... admit.sh <cluster>
# It attaches the group to every instance CAPVULTR made (the provider does not), adds one /32
# rule per node port for each of those addresses and the server's, and removes the rules of
# nodes that are gone. Run it in a loop while autoscaling.
set -euo pipefail

cluster=${1:?usage: admit.sh <cluster>}
: "${VULTR_API_KEY:?}" "${FIREWALL_GROUP_ID:?}" "${SERVER_IP:?}"
api=${VULTR_API_URL:-https://api.vultr.com}
note="minerva-autoscale-$cluster"
rules="v2/firewalls/$FIREWALL_GROUP_ID/rules"

# The key goes to curl on a file descriptor, not on its command line.
call() { # method path [body]
  curl -fsS -X "$1" -H @<(printf 'Authorization: Bearer %s\n' "$VULTR_API_KEY") \
    -H 'Content-Type: application/json' ${3:+--data "$3"} "$api/$2"
}

instances=$(call GET "v2/instances?tag=capvultr:cluster:$cluster&per_page=500")

while read -r id; do
  [ -n "$id" ] || continue
  call PATCH "v2/instances/$id" "$(jq -nc --arg g "$FIREWALL_GROUP_ID" '{firewall_group_id: $g}')" >/dev/null
  echo "attached $FIREWALL_GROUP_ID to $id"
done < <(jq -r --arg g "$FIREWALL_GROUP_ID" '(.instances // [])[] | select(.firewall_group_id != $g) | .id' <<<"$instances")

# "subnet protocol port", one line per rule there should be. Without nodes there is none.
wanted=$(jq -r --arg server "$SERVER_IP" '
  [(.instances // [])[].main_ip | select(. != "" and . != "0.0.0.0")]
  | if length == 0 then empty else (. + [$server])[] end
  | . as $ip | ("tcp 6443", "tcp 10250", "tcp 4240", "udp 8472") | "\($ip) \(.)"' <<<"$instances")

existing=$(call GET "$rules?per_page=500" |
  jq -r --arg n "$note" '(.firewall_rules // [])[] | select(.notes == $n) | "\(.subnet) \(.protocol) \(.port) \(.id)"')

while read -r ip protocol port; do
  [ -n "$ip" ] || continue
  grep -q "^$ip $protocol $port " <<<"$existing" && continue
  call POST "$rules" "$(jq -nc --arg ip "$ip" --arg p "$protocol" --arg port "$port" --arg n "$note" \
    '{ip_type: "v4", protocol: $p, subnet: $ip, subnet_size: 32, port: $port, notes: $n}')" >/dev/null
  echo "admitted $ip $protocol/$port"
done <<<"$wanted"

while read -r ip protocol port id; do
  [ -n "$ip" ] || continue
  grep -qxF "$ip $protocol $port" <<<"$wanted" && continue
  call DELETE "$rules/$id" >/dev/null
  echo "removed $ip $protocol/$port"
done <<<"$existing"
