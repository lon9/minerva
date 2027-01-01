#!/usr/bin/env bash
# smoke-image-start.sh PLATFORM IMAGE...: starts each local image with no configuration
# and no network, and passes when its program runs on that platform: it keeps running,
# or it exits with its own message (a service refuses to start without configuration).
# It fails when the program cannot execute or crashes. A non-native platform runs under
# QEMU through the host's binfmt_misc (ADR-0144); it proves nothing about behaviour.
# It does not prove the architecture either: an amd64 host runs an amd64 binary
# natively even in an arm64 image. scripts/check-image-arch checks that.
set -euo pipefail

[ $# -ge 2 ] || { echo "usage: $0 PLATFORM IMAGE..." >&2; exit 2; }
platform=$1
shift

# Seconds a program may run before it counts as started.
RUN_SECONDS=${RUN_SECONDS:-30}
CRASH_PATTERN='exec format error|qemu: uncaught target signal|^panic: |^fatal error: |no such file or directory: unknown'

failed=0
for image in "$@"; do
  name=smoke-$$-$RANDOM
  status=0
  out=$(timeout "$RUN_SECONDS" docker run --name "$name" --platform "$platform" --network none --pull never "$image" 2>&1) || status=$?
  docker rm -f "$name" >/dev/null 2>&1 || true
  reason=""
  if grep -qE "$CRASH_PATTERN" <<<"$out"; then
    reason="the program crashed or cannot execute"
  elif [ "$status" -ne 124 ]; then
    case $status in
      125 | 126 | 127) reason="docker could not run it (exit $status)" ;;
      *) if [ "$status" -ge 128 ]; then reason="killed by a signal (exit $status)"; elif [ -z "$out" ]; then reason="exited $status without any output"; fi ;;
    esac
  fi
  if [ -n "$reason" ]; then
    echo "FAIL $image ($platform): $reason" >&2
    tail -n 20 <<<"$out" >&2
    failed=1
  else
    echo "ok   $image ($platform) exit=$status: $(tail -n 1 <<<"$out" | cut -c1-150)"
  fi
done
exit "$failed"
