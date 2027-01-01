#!/usr/bin/env bash
# Runs inside a Pod (window.sh, phase bare). Mode "ws": what a Workspace does with a bare repository
# on the shared Volume ($2/minerva.git) and a local working tree ($3), against the same steps on a
# local copy of the bare repository. Mode "tree": a full checkout written onto the Volume.
#   usage: bare-steps.sh ws <volume-dir> <local-dir> | tree <source-bare> <target-dir>
set -uo pipefail
mode=${1:?ws|tree}
git config --global user.email check@example.com
git config --global user.name check
git config --global --add safe.directory '*'
step() {
	local name=$1 s e
	shift
	s=$(date +%s%N)
	if "$@" >/tmp/step.log 2>&1; then
		e=$(date +%s%N)
		echo "STEP $name $(((e - s) / 1000000))"
	else
		echo "STEP $name FAILED"
		tail -n 3 /tmp/step.log | sed 's/^/  | /'
	fi
}
if [ "$mode" = tree ]; then
	src=$2 dst=$3
	mkdir -p "$dst"
	step tree_checkout git clone -q "$src" "$dst/wt"
	echo "INFO tree_files $(find "$dst/wt" -type f -not -path '*/.git/*' | wc -l)"
	step tree_status git -C "$dst/wt" status -s
	exit 0
fi
V=$2 L=$3 b=ws-$(hostname)
mkdir -p "$L"
step vol_to_local_bare git clone -q --bare "$V/minerva.git" "$L/base.git"
for kind in vol local; do
	if [ $kind = vol ]; then R=$V/minerva.git; else R=$L/base.git; fi
	step "${kind}_clone_shared" git clone -q --shared "$R" "$L/sh-$kind"
	step "${kind}_clone_full" git clone -q "$R" "$L/full-$kind"
	step "${kind}_status" git -C "$L/sh-$kind" status -s
	step "${kind}_log" bash -c "git -C $L/sh-$kind log --oneline -n 500 >/dev/null"
	step "${kind}_diff" bash -c "git -C $L/sh-$kind diff HEAD~100 --stat >/dev/null"
	step "${kind}_commit" bash -c "cd $L/sh-$kind && echo x >> README.md && git commit -qam c-$b"
	step "${kind}_push" git -C "$L/sh-$kind" push -q "$R" "HEAD:refs/heads/$b-$kind"
done
