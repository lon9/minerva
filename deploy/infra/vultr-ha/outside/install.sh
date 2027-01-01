#!/usr/bin/env bash
# Sets up the server outside the cluster (../outside.tf) over SSH: S3 storage with three locked buckets
# behind HTTPS, and a monitor that says in Discord when the Platform's heartbeat stops or its console
# does not answer. It stands in, in a rehearsal, for the providers production-install.md names.
#
#   outside/install.sh       after `tofu apply`, outputs.sh and cloud-init on that server
#
#   MINERVA_MC_STATE           state directory; the keys are made once under outside/ there
#   MINERVA_MC_OUTPUTS         what outputs.sh printed (default $MINERVA_MC_STATE/outputs.json)
#   ALERTMANAGER_WEBHOOK_URL   the Discord webhook, the one the Platform's alerts go to
#   OUTSIDE_CERT_FILE          certificate and chain of backup.<domain> (default: README, Certificate)
#   OUTSIDE_KEY_FILE           its private key
#   OUTSIDE_LOCK_DAYS          how long nobody but the storage's administrator can delete (default 1)
#
# Run it again after changing a file here or renewing the certificate: the keys and the data stay.
set -euo pipefail

here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
die() { printf 'outside/install.sh: %s\n' "$*" >&2; exit 1; }
: "${MINERVA_MC_STATE:?set MINERVA_MC_STATE}"
outputs=${MINERVA_MC_OUTPUTS:-$MINERVA_MC_STATE/outputs.json}
cert=${OUTSIDE_CERT_FILE:-$MINERVA_MC_STATE/tls/certificates/outside.crt}
key=${OUTSIDE_KEY_FILE:-$MINERVA_MC_STATE/tls/certificates/outside.key}
webhook=${ALERTMANAGER_WEBHOOK_URL:-}
days=${OUTSIDE_LOCK_DAYS:-1}

[ -r "$outputs" ] || die "cannot read $outputs: run outputs.sh first"
server=$(jq -ce '.outside.value // empty' "$outputs") || die "no server outside the cluster: set outside = true in terraform.tfvars and apply"
host=$(jq -er .host <<<"$server") target=$(jq -er .ssh <<<"$server")
domain=$(jq -er .platform_domain.value "$outputs") || die "no platform_domain in $outputs"
[ -n "$webhook" ] || die "set ALERTMANAGER_WEBHOOK_URL: a monitor that tells nobody is none"
[[ $webhook =~ ^https://(discord|discordapp)\.com/api/webhooks/[A-Za-z0-9/_-]+$ ]] || die "ALERTMANAGER_WEBHOOK_URL is not a Discord webhook"
[[ $days =~ ^[1-9][0-9]?$ ]] || die "OUTSIDE_LOCK_DAYS: a number of days, 1 to 99"
for f in "$cert" "$key"; do [ -r "$f" ] || die "cannot read $f (README, Certificate)"; done

umask 077
state=$MINERVA_MC_STATE/outside
mkdir -p "$state"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# Made once: the cluster keeps using what it was given.
make_key() {
  [ -s "$state/$1" ] || printf 'ACCESS_KEY_ID=%s\nACCESS_SECRET_KEY=%s\n' "$(openssl rand -hex 10)" "$(openssl rand -hex 20)" >"$state/$1"
}
for f in admin postgres-backup etcd-backup backup-destination; do make_key "$f.env"; done
[ -s "$state/ping-token" ] || openssl rand -hex 20 | tr -d '\n' >"$state/ping-token"
value() { sed -n "s/^$2=//p" "$state/$1"; }
ping_token=$(<"$state/ping-token")

# identity NAME FILE ACTION...
identity() {
  local name=$1 file=$2
  shift 2
  value "$file" ACCESS_SECRET_KEY | jq -Rc --arg name "$name" --arg id "$(value "$file" ACCESS_KEY_ID)" \
    '{name: $name, credentials: [{accessKey: $id, secretKey: .}], actions: $ARGS.positional}' --args "$@"
}
{
  identity admin admin.env Admin Read List Tagging Write
  identity postgres postgres-backup.env {Read,List,Tagging,Write}:minerva-postgres
  identity etcd etcd-backup.env {Read,List,Tagging,Write}:minerva-etcd
  # Write admits a delete too; buckets.sh takes it away with the bucket's policy.
  identity replica backup-destination.env {Read,List,Tagging,Write}:minerva-replica
} | jq -s '{identities: .}' >"$work/s3.json"

# fill FILE: replaces @@NAME@@. In bash, so that no secret is in a process list.
fill() {
  local text
  text=$(<"$here/$1")
  text=${text//@@HOST@@/"$host"}
  text=${text//@@DOMAIN@@/"$domain"}
  text=${text//@@PING_TOKEN@@/"$ping_token"}
  text=${text//@@WEBHOOK@@/"$webhook"}
  text=${text//@@DAYS@@/"$days"}
  printf '%s\n' "$text" >"$work/$1"
}
for f in Caddyfile gatus.yaml buckets.sh compose.yaml; do fill "$f"; done
cp "$state/admin.env" "$work/admin.env"
cp "$cert" "$work/tls.crt"
cp "$key" "$work/tls.key"

# The directory is root's alone; the files in it are readable because not every container runs as root.
tar -C "$work" --mode='u=rw,go=r,a+X' --owner=0 --group=0 -cf - . |
  ssh -o BatchMode=yes -o StrictHostKeyChecking=accept-new -o UserKnownHostsFile="$MINERVA_MC_STATE/known_hosts" "$target" \
    'set -e
     sudo mkdir -p /opt/minerva-outside/config
     sudo chmod 700 /opt/minerva-outside
     sudo tar -C /opt/minerva-outside/config --no-same-permissions -xf -
     cd / && sudo docker compose --project-directory /opt/minerva-outside/config up -d --force-recreate --quiet-pull --remove-orphans
     sudo docker compose --project-directory /opt/minerva-outside/config run --rm -T buckets' ||
  die "the server was not set up"

cat <<EOF
# For the shell that runs wire.sh. $state holds the keys: keep a copy of it with the others (production-install.md, 3).
export MINERVA_BACKUP_ENDPOINT=https://$host
export MINERVA_BACKUP_REGION=us-east-1
export MINERVA_BACKUP_BUCKET=minerva-replica
export MINERVA_POSTGRES_BACKUP_BUCKET=minerva-postgres
export MINERVA_BACKUP_CREDENTIALS_FILE=$state/backup-destination.env
export MINERVA_POSTGRES_BACKUP_CREDENTIALS_FILE=$state/postgres-backup.env
export MINERVA_ETCD_BACKUP_CREDENTIALS_FILE=$state/etcd-backup.env
# etcd-snapshot.yaml: endpointURL and region as above, bucket minerva-etcd
# .env of the production working tree: ALERTMANAGER_HEARTBEAT_URL=https://$host/ping/<the content of $state/ping-token>
EOF
