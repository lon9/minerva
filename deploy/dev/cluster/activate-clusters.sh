# shellcheck shell=bash
# Sourced by bootstrap.sh, which defines op (the Operator CLI).

# activate_dev_cluster ID: a workload-only cluster registers as STANDBY (ADR-0146) and takes no
# Project until it is ACTIVE. The dev stack records the acceptance check itself: nothing checks the
# cluster here, which is only right for a throwaway Kind cluster. Only a STANDBY cluster is touched,
# so one a developer drained stays drained.
activate_dev_cluster() {
  local id=$1 info fingerprint
  info=$(op clusters list -o json | jq -ce --arg id "$id" '.[] | select(.clusterId == $id)') || {
    echo "cluster $id is not registered with Project Service (was stack.sh up run with DEV_WORKLOAD_CLUSTERS?)" >&2
    return 1
  }
  [ "$(jq -r .state <<<"$info")" = STANDBY ] || return 0
  fingerprint=$(jq -r .connectionFingerprint <<<"$info")
  op clusters record-verification "$id" --fingerprint "$fingerprint" --yes >/dev/null
  op clusters set-state "$id" ACTIVE --yes >/dev/null
  echo "==> $id: STANDBY -> ACTIVE"
}
