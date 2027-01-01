# shellcheck shell=bash
# `wire.sh evidence`: what cannot be fetched again once a cluster is destroyed. Sourced by wire.sh.
#
# Secrets and ConfigMaps are never requested, env values and the last-applied annotation are blanked in
# JSON, and every file passes mc_redact. Free-form log text can still hold what no pattern matches:
# look through a directory before sharing it.

MC_EVIDENCE_SERIES='up ALERTS ALERTS_FOR_STATE workqueue_depth process_resident_memory_bytes go_goroutines'

# mc_redact: stdin to stdout. A one-line key is replaced first, or the range would run on to the next END.
# A value has 6+ characters and no bracket, so that `"secret": {` and `Token": false` stay JSON.
mc_redact() {
  sed -E \
    -e 's/-----BEGIN [A-Z ]*PRIVATE KEY-----.*-----END [A-Z ]*PRIVATE KEY-----/REDACTED_KEY/g' \
    -e '/-----BEGIN [A-Z ]*PRIVATE KEY-----/,/-----END [A-Z ]*PRIVATE KEY-----/c\REDACTED_KEY' \
    -e 's/eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]*/REDACTED_JWT/g' \
    -e 's/(Bearer )[^ "'\''\\]{6,}/\1REDACTED/gI' \
    -e 's#([a-z][a-z0-9+.-]*://[^:/@ "]*:)[^@/ "\\]+@#\1REDACTED@#gI' \
    -e 's/((password|passwd|secret|token|api[_-]?key|access[_-]?key)(\\?["'\''])?[=:] ?(\\?["'\''])?)[^]"'\'' ,&\\{}[]{6,}/\1REDACTED/gI' \
    -e 's/(ghp_|gho_|ghs_|github_pat_)[A-Za-z0-9_]+/REDACTED_GITHUB/g' \
    -e 's/K10[0-9a-f]{20,}::[^ "\\]+/REDACTED_K3S_TOKEN/g' \
    -e 's#(discord(app)?\.com/api/webhooks/|hooks\.slack\.com/services/)[^ "\\]+#\1REDACTED#g'
}

MC_EVIDENCE_JSON='walk(if type == "object" then
  del(.managedFields)
  | (if (.annotations? | type) == "object" then del(.annotations["kubectl.kubernetes.io/last-applied-configuration"]) else . end)
  | (if (.env? | type) == "array" then .env |= map(if type == "object" and has("value") then .value = "REDACTED" else . end)
     elif (.env? | type) == "object" then .env |= map_values("REDACTED") else . end)
  # A ConfigRevision holds the values of a ConfigMap.
  | (if .kind? == "ConfigRevision" and (.spec.data? | type) == "object" then .spec.data |= map_values("REDACTED") else . end)
  else . end)'

# evidence_save FILE COMMAND...: the redacted stdout of COMMAND. A failure is noted and collection goes on.
evidence_save() {
  local file=$1; shift
  mkdir -p "$(dirname "$file")"
  if ! "$@" </dev/null 2>"$EV_DIR/.stderr" | mc_redact >"$file"; then
    printf '%s: %s\n' "${file#"$EV_DIR"/}" "$(mc_redact <"$EV_DIR/.stderr" | tail -n 1)" >>"$EV_DIR/errors.txt"
    return 1
  fi
  if [[ $file == *.json ]] && ! jq -es . "$file" >/dev/null 2>&1; then
    printf '%s: not valid JSON\n' "${file#"$EV_DIR"/}" >>"$EV_DIR/errors.txt"
  fi
}

evidence_k() { local id=$1; shift; k "$id" --request-timeout=30s "$@"; }
evidence_json() { local id=$1; shift; evidence_k "$id" "$@" -o json | jq "$MC_EVIDENCE_JSON"; }

evidence_cluster() {
  local id=$1 dir=$EV_DIR/$1 file list ns pod container restarts crd containers name node_dir
  log "$id: node logs"
  for name in $(cluster_nodes "$id"); do
    node_dir=$dir/node
    [ "$LAYOUT" != combined ] || node_dir+=/$name
    for file in cloud-init.log cloud-init-output.log; do
      evidence_save "$node_dir/$file" ssh_node "$name" "sudo cat /var/log/$file" || true
    done
    # A bare node has no k3s until `clusters create`, so a missing unit is not a failure.
    evidence_save "$node_dir/k3s.log" ssh_node "$name" "sudo journalctl -u k3s --no-pager" || true
  done
  if [ ! -f "$(kc "$id")" ]; then
    log "$id: no $(kc "$id"), node logs only (copy the cluster's kubeconfig there to collect the rest)"
    return
  fi
  # One request first: an unreachable cluster would otherwise cost a timeout per file.
  if ! evidence_save "$dir/resources.txt" evidence_k "$id" get nodes,namespaces,deployments,statefulsets,daemonsets,jobs,cronjobs,pods,services,persistentvolumeclaims,persistentvolumes -A -o wide; then
    return
  fi
  log "$id: resources, events and Pod logs"
  evidence_save "$dir/events.txt" evidence_k "$id" get events -A --sort-by=.lastTimestamp -o wide || true
  evidence_save "$dir/pods.json" evidence_json "$id" get pods -A || true
  list=$(evidence_k "$id" get crd -o name </dev/null 2>/dev/null |
    grep -E '\.(paas\.dev|cert-manager\.io|cnpg\.io|serving\.knative\.dev|cluster\.x-k8s\.io)$' || true)
  for crd in $list; do
    crd=${crd#*/}
    evidence_save "$dir/custom/$crd.json" evidence_json "$id" get "$crd" -A || true
  done
  if ! containers=$(jq -r '.items[] | .metadata as $m
    | ([.status.containerStatuses[]?, .status.initContainerStatuses[]?] | map({(.name): .restartCount}) | add // {}) as $r
    | (.spec.initContainers[]?, .spec.containers[]) | "\($m.namespace) \($m.name) \(.name) \($r[.name] // 0)"' "$dir/pods.json" 2>/dev/null); then
    printf '%s: no Pod logs, the Pod list is unreadable\n' "$id" >>"$EV_DIR/errors.txt"
    containers=
  fi
  while read -r ns pod container restarts; do
    [ -n "$ns" ] || continue
    file=$dir/logs/$ns/$pod.$container
    evidence_save "$file.log" evidence_k "$id" logs -n "$ns" "$pod" -c "$container" --timestamps || true
    [ "$restarts" = 0 ] ||
      evidence_save "$file.previous.log" evidence_k "$id" logs -n "$ns" "$pod" -c "$container" --timestamps --previous || true
  done <<<"$containers"
  evidence_prometheus "$id"
}

# The series of the last MINERVA_MC_EVIDENCE_HOURS (default 24), where the cluster has a Prometheus.
evidence_prometheus() {
  local id=$1 end start series
  evidence_k "$id" get service -n monitoring prometheus </dev/null >/dev/null 2>&1 || return 0
  end=$(date +%s)
  start=$((end - ${MINERVA_MC_EVIDENCE_HOURS:-24} * 3600))
  for series in $MC_EVIDENCE_SERIES; do
    evidence_save "$EV_DIR/$id/prometheus/$series.json" evidence_k "$id" get --raw \
      "/api/v1/namespaces/monitoring/services/prometheus:9090/proxy/api/v1/query_range?query=$series&start=$start&end=$end&step=60" || true
  done
}

step_evidence() {
  local all id want
  all=$(jq -r '.nodes.value | keys[]' <<<"$OUT")
  for want in "$@"; do
    grep -qxF -- "$want" <<<"$all" || die "$want is not a cluster ($(echo $all))"
  done
  [ $# -gt 0 ] && all=$*
  umask 077
  EV_DIR=$STATE/evidence/$(date -u +%Y%m%dT%H%M%S.%NZ)
  mkdir -p "$EV_DIR"
  for id in $all; do evidence_cluster "$id"; done
  rm -f "$EV_DIR/.stderr"
  log "evidence in $EV_DIR"
  [ ! -s "$EV_DIR/errors.txt" ] || die "incomplete, see $EV_DIR/errors.txt"
}
