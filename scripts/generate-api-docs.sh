#!/usr/bin/env bash
# Regenerates the API reference (docs/design/docs-portal-design.md) as two files so the tenant Web Console
# bundle never contains Operator-facing RPCs: generated/api/index.md (tenant) and
# generated/api-operator/operator.md (operator). A proto is operator-facing when its file name has
# "platform" in it (*_platform.proto, *_platform_admin.proto), ends in _operator.proto
# (ai_operator.proto) or is under serviceoperator/.
# Run via `make docs`.
set -euo pipefail

cd "$(dirname "$0")/.."

rm -rf web/packages/docs-content/generated/api web/packages/docs-content/generated/api-operator

tenant_args=()
operator_args=()
while IFS= read -r f; do
  tenant_args+=(--exclude-path "$f")
  operator_args+=(--path "$f")
done < <(find proto/paas \( -name '*platform*.proto' -o -name '*_operator.proto' -o -path '*/serviceoperator/*.proto' \) | sort)

buf generate --template buf.gen.docs-tenant.yaml "${tenant_args[@]}"
buf generate --template buf.gen.docs-operator.yaml "${operator_args[@]}"
