#!/usr/bin/env bash
# Spike runner for kv-service (Phase 0 C1/C2/C3/C5). Usage: run.sh up|probe|down
set -euo pipefail
K="kubectl --context kind-minerva-dev -n kv-spike"
cd "$(dirname "$0")"
case "${1:-}" in
up)
  kubectl --context kind-minerva-dev apply -f - <<<'{"apiVersion":"v1","kind":"Namespace","metadata":{"name":"kv-spike","labels":{"pod-security.kubernetes.io/enforce":"restricted"}}}'
  d=$(mktemp -d); trap 'rm -rf $d' EXIT
  openssl req -x509 -newkey rsa:2048 -nodes -keyout $d/ca.key -out $d/ca.crt -subj /CN=kv-ca -days 2 2>/dev/null
  openssl req -newkey rsa:2048 -nodes -keyout $d/tls.key -out $d/tls.csr -subj /CN=kvs 2>/dev/null
  printf 'subjectAltName=DNS:kvs,DNS:kvs.kv-spike.svc\n' > $d/ext
  openssl x509 -req -in $d/tls.csr -CA $d/ca.crt -CAkey $d/ca.key -CAcreateserial -out $d/tls.crt -days 2 -extfile $d/ext 2>/dev/null
  $K create secret generic kvs-tls --from-file=$d/tls.crt --from-file=$d/tls.key --from-file=$d/ca.crt --dry-run=client -o yaml | $K apply -f -
  pw=$(openssl rand -hex 16)
  # app: no @admin, no module; default user off.
  printf 'user default off\nuser app on >%s ~* &* +@all -@admin -module\n' "$pw" > $d/users.acl
  $K create secret generic kvs-acl --from-file=$d/users.acl --dry-run=client -o yaml | $K apply -f -
  echo "$pw" > /tmp/kv-spike-pw
  $K apply -f kv-spike.yaml
  $K rollout status deploy/kvs --timeout=120s
  ;;
probe)
  pw=$(cat /tmp/kv-spike-pw)
  $K exec deploy/kvs -- sh -c "
    c='valkey-cli --tls --cacert /tls/ca.crt --user app --pass $pw --no-auth-warning'
    echo PING:; \$c PING
    for cmd in 'CONFIG GET maxmemory' 'CONFIG SET maxmemory 1' 'DEBUG SLEEP 0' 'SHUTDOWN NOSAVE' 'REPLICAOF 1.2.3.4 1' 'ACL LIST' 'FLUSHALL' 'KEYS *' 'MODULE LIST' 'INFO memory' 'SCRIPT FLUSH' 'CLIENT LIST' 'SET a b' 'GET a'; do
      echo \"== \$cmd\"; \$c \$cmd 2>&1 | head -3
    done
    echo '== default user:'; valkey-cli --tls --cacert /tls/ca.crt PING 2>&1 | head -2
    echo '== no-TLS port:'; valkey-cli -p 6379 PING 2>&1 | head -2
    echo '== rdb written?'; ls -la /data
  "
  $K top pod 2>&1 || true
  ;;
down)
  kubectl --context kind-minerva-dev delete ns kv-spike --wait=false
  ;;
esac
