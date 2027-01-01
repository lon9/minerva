#!/usr/bin/env bash
# Item 4 prep: build bw1..bw3 (3 incompressible random layers of $LAYER_MB MiB each, different content per image so
# the cache can never dedupe one against another) and push them to the upstream under Project A with the publisher cred.
source "$(dirname "$0")/lib.sh"
LAYER_MB=${LAYER_MB:-64}
PREFIX=${PREFIX:-bw}   # images are ${PREFIX}1..${PREFIX}3; use a new prefix to get a cold cache for a re-run
work=$SPIKE_DIR/bw; mkdir -p "$work"
for n in ${PREFIX}1 ${PREFIX}2 ${PREFIX}3; do
  printf 'FROM busybox:1.36\nRUN head -c %d /dev/urandom > /l1\nRUN head -c %d /dev/urandom > /l2\nRUN head -c %d /dev/urandom > /l3\n' \
    $((LAYER_MB*1048576)) $((LAYER_MB*1048576)) $((LAYER_MB*1048576)) > "$work/Dockerfile.$n"
  docker build -q --no-cache -f "$work/Dockerfile.$n" -t spike-$n:v1 "$work" >/dev/null
  docker save spike-$n:v1 -o "$work/$n.tar"
  read -r u p < "$SPIKE_DIR/pub-a.cred"
  docker run --rm --network kind -v "$work:/w:ro" "$SKOPEO_IMAGE" copy --dest-tls-verify=false --dest-creds "$u:$p" \
    docker-archive:/w/$n.tar "docker://$UPSTREAM/$PROJECT_A/$n:v1"
  rm -f "$work/$n.tar"
  echo "$n digest: $(skopeo_run pub-a inspect --format '{{.Digest}}' docker://$UPSTREAM/$PROJECT_A/$n:v1)"
done
