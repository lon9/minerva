#!/usr/bin/env bash
# Cross-compiles the minerva and minerva-operator CLIs for common OS/arch
# targets, embedding the build version into each binary's own `version` var
# via -ldflags (docs/todo/cli-sdk-implementation-todo.md Phase 6,
# docs/todo/operator-cli-sdk-implementation-todo.md Phase 6). minerva-operator is
# included unconditionally and ships with public releases as a separate
# artifact from the tenant CLI (decided in docs/design/operator-cli-sdk-design.md
# 11 章).
#
# Usage: scripts/build-cli.sh [version]
# version defaults to `git describe --tags --match 'v*' --always --dirty`, falling back
# to "dev" outside a git checkout (matches each CLI's own "dev" zero-value
# default for an unversioned build).
set -euo pipefail

cd "$(dirname "$0")/.."

VERSION="${1:-$(git describe --tags --match 'v*' --always --dirty 2>/dev/null || echo dev)}"
DIST_DIR="dist"
LDFLAGS="-s -w -X main.version=${VERSION}"

TARGETS=(
  "linux amd64"
  "linux arm64"
  "darwin amd64"
  "darwin arm64"
  "windows amd64"
)

BINARIES=(
  "minerva ./cli/cmd/minerva"
  "minerva-operator ./cli-operator/cmd/minerva-operator"
)

rm -rf "$DIST_DIR"
mkdir -p "$DIST_DIR"

for binary in "${BINARIES[@]}"; do
  read -r name package <<<"$binary"
  for target in "${TARGETS[@]}"; do
    read -r goos goarch <<<"$target"
    ext=""
    if [ "$goos" = "windows" ]; then
      ext=".exe"
    fi
    out="${DIST_DIR}/${name}-${goos}-${goarch}${ext}"
    echo "Building ${out} (version ${VERSION})..."
    GOOS="$goos" GOARCH="$goarch" CGO_ENABLED=0 go build -trimpath -ldflags "$LDFLAGS" -o "$out" "$package"
  done
done

# The notices cover the union of the dependencies of all targets: some are OS specific.
echo "Writing license notices..."
for binary in "${BINARIES[@]}"; do
  read -r name package <<<"$binary"
  # minerva is Apache-2.0; minerva-operator is AGPL-3.0 and links Apache-2.0 code of this repo.
  own=(cli/LICENSE)
  if [ "$name" = "minerva-operator" ]; then
    own=(LICENSE cli/LICENSE)
  fi
  for target in "${TARGETS[@]}"; do
    read -r goos goarch <<<"$target"
    GOOS="$goos" GOARCH="$goarch" CGO_ENABLED=0 go list -deps \
      -f '{{with .Module}}{{if not .Main}}{{.Path}}{{"\t"}}{{.Version}}{{"\t"}}{{.Dir}}{{"\t"}}{{$.Dir}}{{end}}{{end}}' "$package"
  done | sort -u | python3 -I scripts/license-notices.py \
    "$(go env GOROOT)" "${DIST_DIR}/${name}-licenses.txt" "$name" "${own[@]}"
done

echo "Writing checksums..."
if command -v sha256sum >/dev/null 2>&1; then
  (cd "$DIST_DIR" && sha256sum minerva-* > checksums.txt)
else
  (cd "$DIST_DIR" && shasum -a 256 minerva-* > checksums.txt)
fi

echo "Done. Artifacts in ${DIST_DIR}/:"
ls -la "$DIST_DIR"
