#!/usr/bin/env bash
# Prints the Go packages one CI test job runs, one import path per line.
#
# The package sets are defined here once and used by both .github/workflows/ci.yml
# (`go test $(scripts/ci-go-packages.sh <set>)`) and scripts/check-ci-filters, which
# verifies that each job's paths-filter covers the set's dependencies. A new package
# lands in `unit` by default, so it cannot be forgotten the way a hand-written list can.
#
# Sets:
#   unit              everything cheap: needs no Docker and no envtest
#   docker            Docker-backed tests outside db/ and e2e/ (slow; own job)
#   web-console-image builds the web-console image (minutes; main only)
#   db-other          db/... packages without a dedicated shard (see db_shard_re)
#
# db/..., e2e/... and the envtest suites are run by their own CI jobs.
set -euo pipefail

cd "$(dirname "$0")/.."

mod="github.com/lon9/minerva"
docker_re="^${mod}/(services/(pubsub|storage|audit)|cmd|apps/agent-orchestrator/internal/workdb)(/|\$)"
image_re="^${mod}/deploy/images/web-console\$"
own_job_re="^${mod}/(db|e2e|tmp)(/|\$)"
db_shard_re="^${mod}/db/(repo|auditch|projectrepo|auditchrepo|notificationrepo)\$"

# `./...` does not cross into sdk/go or apps/agent-orchestrator, their own modules in go.work.
all_packages() { go list ./... ./sdk/go/... ./apps/agent-orchestrator/...; }

case "${1:-}" in
unit)
	all_packages | grep -v -E "${own_job_re}" | grep -v -E "${docker_re}|${image_re}"
	;;
docker)
	all_packages | grep -E "${docker_re}"
	;;
web-console-image)
	all_packages | grep -E "${image_re}"
	;;
db-other)
	go list ./db/... | grep -v -E "${db_shard_re}"
	;;
*)
	echo "usage: $0 unit|docker|web-console-image|db-other" >&2
	exit 2
	;;
esac
