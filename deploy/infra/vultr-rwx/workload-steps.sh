#!/usr/bin/env bash
# Runs inside a test Pod (see window.sh, phase workload). Prints "STEP <name> <milliseconds>" lines
# for what a Workspace does on a shared Volume: clone, `git clone --shared`, commit, build, test,
# and a large checkout. A failing step prints "STEP <name> FAILED" and the run goes on.
#   usage: workload-steps.sh <clone|work|all> <dir>
# <dir> is the Volume's mount (or an emptyDir for the baseline). Needs git, go, network.
set -uo pipefail

mode=${1:?clone|work|all}
dir=${2:?directory}
APP_REPO=${APP_REPO:-https://github.com/caddyserver/caddy}
BIG_REPO=${BIG_REPO:-https://github.com/kubernetes/kubernetes}
export GOCACHE=$dir/gocache GOMODCACHE=$dir/gomod GOFLAGS=-mod=mod HOME=${HOME:-/tmp}
git config --global user.email check@example.com
git config --global user.name check
git config --global --add safe.directory '*'

step() { # name command...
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

mkdir -p "$dir"
if [ "$mode" = clone ] || [ "$mode" = all ]; then
	rm -rf "$dir/app" "$dir/big"
	step clone_app git clone -q "$APP_REPO" "$dir/app"
	step clone_big_shallow git clone -q --depth 1 "$BIG_REPO" "$dir/big"
	echo "INFO big_files $(find "$dir/big" -type f -not -path '*/.git/*' | wc -l)"
fi
if [ "$mode" = work ] || [ "$mode" = all ]; then
	rm -rf "$dir/ws" "$dir/gocache" "$dir/gomod"
	step clone_shared git clone -q --shared "$dir/app" "$dir/ws"
	step commit bash -c "cd '$dir/ws' && echo '// check' >> README.md && git commit -qam check"
	step go_mod_download bash -c "cd '$dir/ws' && go mod download"
	step go_build bash -c "cd '$dir/ws' && go build -o '$dir/caddy-bin' ./cmd/caddy"
	step go_build_cached bash -c "cd '$dir/ws' && touch cmd/caddy/main.go && go build -o '$dir/caddy-bin' ./cmd/caddy"
	step go_test bash -c "cd '$dir/ws' && go test ./caddyconfig/... ./modules/caddyhttp/..."
	step big_status bash -c "cd '$dir/big' && git status -s"
	step big_list bash -c "find '$dir/big' -type f | wc -l"
	step big_grep bash -c "cd '$dir/big' && grep -rl 'ReadWriteMany' --include='*.go' . | wc -l"
	step big_remove rm -rf "$dir/big"
fi
