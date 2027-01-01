#!/usr/bin/env bash
# Fails when a migration that already shipped in a release was changed, renamed or deleted
# (ADR-0143 decision 5, IMP-74). The baseline is the newest `v*` tag reachable from HEAD.
# Before the first release there is no tag and the check passes: AGENTS.md's compatibility
# policy lets migrations be edited in place until then. New files (status A) are always fine.
#
# Every `db/**/migrations/` directory is covered; the working tree counts too, so a local
# run catches an edit before it is committed.
set -euo pipefail

cd "$(git rev-parse --show-toplevel)"

base="$(git describe --tags --abbrev=0 --match 'v*' 2>/dev/null || true)"
if [ -z "$base" ]; then
	echo "check-migrations: no release tag (v*) yet; migrations may still be edited in place."
	exit 0
fi

# Rename detection is off (--no-renames) so a rename shows up as a delete of the old name.
changed="$(git diff --no-renames --name-status "$base" -- ':(glob)db/**/migrations/*' | awk '$1 != "A" { print $1 "\t" $2 }')"
if [ -n "$changed" ]; then
	echo "check-migrations: these migrations shipped in $base and must not change (add a new numbered migration instead):" >&2
	echo "$changed" >&2
	exit 1
fi
echo "check-migrations: no released migration changed since $base."
