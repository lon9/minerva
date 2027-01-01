#!/bin/sh
# Generates the Operator Console's runtime config.json and enforced CSP from
# env vars at container start (ADR-0016: config is injected at deploy time, so
# one image works across deployments). Mirrors
# deploy/images/web-console/docker-entrypoint.d/40-generate-runtime-config.sh;
# the Operator Console adds platformApiBaseUrl (IamPlatformAdminService sits on
# its own network boundary, ADR-0022) and optional monitoring links (DES-24).
set -eu

CONFIG_PATH="${OPERATOR_CONSOLE_CONFIG_JSON_PATH:-/usr/share/nginx/html/config.json}"
CSP_PATH="${OPERATOR_CONSOLE_CSP_PATH:-/tmp/csp.conf}"

: "${OPERATOR_CONSOLE_HYDRA_PUBLIC_URL:?OPERATOR_CONSOLE_HYDRA_PUBLIC_URL is required}"
: "${OPERATOR_CONSOLE_HYDRA_CLIENT_ID:?OPERATOR_CONSOLE_HYDRA_CLIENT_ID is required}"
: "${OPERATOR_CONSOLE_REDIRECT_URI:?OPERATOR_CONSOLE_REDIRECT_URI is required}"
# Issuer of the ID tokens when it differs from the URL the browser reaches
# Hydra at (empty means the same as the public URL).
HYDRA_ISSUER="${OPERATOR_CONSOLE_HYDRA_ISSUER:-}"
API_BASE_URL="${OPERATOR_CONSOLE_API_BASE_URL:-}"
PLATFORM_API_BASE_URL="${OPERATOR_CONSOLE_PLATFORM_API_BASE_URL:-}"
GRAFANA_URL="${OPERATOR_CONSOLE_GRAFANA_URL:-}"
ALERTMANAGER_URL="${OPERATOR_CONSOLE_ALERTMANAGER_URL:-}"
RUNBOOK_URL="${OPERATOR_CONSOLE_RUNBOOK_URL:-}"

json_escape() {
  printf '%s' "$1" | sed -e 's/\\/\\\\/g' -e 's/"/\\"/g'
}

origin_of() {
  printf '%s' "$1" | sed -e 's#^\(https\{0,1\}://[^/]*\).*#\1#'
}

is_plain_origin() {
  printf '%s' "$1" | grep -Eq '^https?://[A-Za-z0-9.-]+(:[0-9]+)?$'
}

require_origin() {
  if ! is_plain_origin "$(origin_of "$2")"; then
    echo "$1: '$2' must be an http(s) URL such as https://hydra.example.com" >&2
    exit 1
  fi
}

# Monitoring URLs become anchors in the Console: allow only empty or http(s).
require_http_url_or_empty() {
  case "$2" in
    "" | http://* | https://*) ;;
    *)
      echo "$1: '$2' must be an http(s) URL" >&2
      exit 1
      ;;
  esac
}

require_origin OPERATOR_CONSOLE_HYDRA_PUBLIC_URL "$OPERATOR_CONSOLE_HYDRA_PUBLIC_URL"
require_http_url_or_empty OPERATOR_CONSOLE_GRAFANA_URL "$GRAFANA_URL"
require_http_url_or_empty OPERATOR_CONSOLE_ALERTMANAGER_URL "$ALERTMANAGER_URL"
require_http_url_or_empty OPERATOR_CONSOLE_RUNBOOK_URL "$RUNBOOK_URL"

CONNECT_SRC="'self' $(origin_of "$OPERATOR_CONSOLE_HYDRA_PUBLIC_URL")"
for pair in "OPERATOR_CONSOLE_API_BASE_URL=$API_BASE_URL" "OPERATOR_CONSOLE_PLATFORM_API_BASE_URL=$PLATFORM_API_BASE_URL"; do
  name="${pair%%=*}"
  value="${pair#*=}"
  case "$value" in
    "" | /*) ;; # same-origin: 'self' already covers it
    *)
      require_origin "$name" "$value"
      CONNECT_SRC="$CONNECT_SRC $(origin_of "$value")"
      ;;
  esac
done

cat > "$CONFIG_PATH" <<EOF
{
  "hydraPublicUrl": "$(json_escape "$OPERATOR_CONSOLE_HYDRA_PUBLIC_URL")",
  "hydraIssuer": "$(json_escape "$HYDRA_ISSUER")",
  "hydraClientId": "$(json_escape "$OPERATOR_CONSOLE_HYDRA_CLIENT_ID")",
  "redirectUri": "$(json_escape "$OPERATOR_CONSOLE_REDIRECT_URI")",
  "apiBaseUrl": "$(json_escape "$API_BASE_URL")",
  "platformApiBaseUrl": "$(json_escape "$PLATFORM_API_BASE_URL")",
  "grafanaUrl": "$(json_escape "$GRAFANA_URL")",
  "alertmanagerUrl": "$(json_escape "$ALERTMANAGER_URL")",
  "runbookUrl": "$(json_escape "$RUNBOOK_URL")"
}
EOF

cat > "$CSP_PATH" <<EOF
add_header Content-Security-Policy "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self' data:; connect-src $CONNECT_SRC; object-src 'none'; base-uri 'self'; frame-ancestors 'none'" always;
EOF
