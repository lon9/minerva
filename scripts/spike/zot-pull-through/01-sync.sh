#!/usr/bin/env bash
# Item 1: deploy the cache zot with extensions.sync (onDemand) pointing at the Platform zot, using the
# sync-a ServiceAccount (puller on Project A only). Usage: 01-sync.sh [auth]   (auth = bearer on the cache too, item 2)
source "$(dirname "$0")/lib.sh"
source "$ROOT/deploy/dev/cluster/versions.env"
AUTH=${1:-none}
read -r u p < "$SPIKE_DIR/sync-a.cred"
UP=http://zot.registry.svc:5000
creds=$(printf '{"%s":{"username":"%s","password":"%s"}}' "${UP#http://}" "$u" "$p")
auth=''
[ "$AUTH" = auth ] && auth=', "auth": {"bearer": {"realm": "http://minerva-dev-control-plane:30103/token", "service": "minerva-dev-registry", "cert": "/etc/zot/token/tls.crt"}}'
cfg=$(printf '{"distSpecVersion":"1.1.0","storage":{"rootDirectory":"/var/lib/zot","gc":true},"http":{"address":"0.0.0.0","port":"5000","compat":["docker2s2"]%s},"log":{"level":"debug"},"extensions":{"sync":{"credentialsFile":"/etc/zot/sync-credentials.json","registries":[{"urls":["%s"],"onDemand":true,"tlsVerify":false,"maxRetries":1,"retryDelay":"1s","content":[{"prefix":"**"}]}]}}}' "$auth" "$UP")
export CFG="$cfg" CREDS="$creds" ZI="$ZOT_IMAGE"
python3 -I - "$(dirname "$0")/zot-cache.yaml" <<'PY' | k apply -f -
import os,sys,json
t=open(sys.argv[1]).read()
ind=lambda s: s.replace("\n","\n    ")
t=t.replace("__CONFIG__",json.dumps(json.loads(os.environ["CFG"]),indent=2).replace("\n","\n    "))
t=t.replace("__CREDS__",json.dumps(json.loads(os.environ["CREDS"]),indent=2).replace("\n","\n    "))
print(t.replace("__ZOT_IMAGE__",os.environ["ZI"]))
PY
k -n registry rollout restart deploy/zot-cache >/dev/null
k -n registry rollout status deploy/zot-cache --timeout=120s
