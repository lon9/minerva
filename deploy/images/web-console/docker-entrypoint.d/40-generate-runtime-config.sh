#!/bin/sh
# Generates the SPA's runtime config.json from env vars at container start
# (ADR-0016: config is injected at deploy time, not baked in at build
# time, so the same distributed image works across deployments without a
# rebuild). Follows the nginx official image's convention of running every
# executable script under /docker-entrypoint.d/ before nginx starts.
set -eu

CONFIG_PATH="${WEB_CONSOLE_CONFIG_JSON_PATH:-/usr/share/nginx/html/config.json}"

# Fail fast (coding-style: validate at system boundaries) rather than
# silently writing a config.json with an empty hydraPublicUrl/clientId/
# redirectUri, which would only surface as a broken login at runtime.
: "${WEB_CONSOLE_HYDRA_PUBLIC_URL:?WEB_CONSOLE_HYDRA_PUBLIC_URL is required}"
: "${WEB_CONSOLE_HYDRA_CLIENT_ID:?WEB_CONSOLE_HYDRA_CLIENT_ID is required}"
: "${WEB_CONSOLE_REDIRECT_URI:?WEB_CONSOLE_REDIRECT_URI is required}"
WEB_CONSOLE_API_BASE_URL="${WEB_CONSOLE_API_BASE_URL:-}"
# The ID token's iss when Hydra's issuer is not the URL the browser reaches it
# at; empty means the same as WEB_CONSOLE_HYDRA_PUBLIC_URL.
WEB_CONSOLE_HYDRA_ISSUER="${WEB_CONSOLE_HYDRA_ISSUER:-}"
# The port Applications and Functions are served on when it is not the standard
# 443 (the local dev cluster); empty means 443. The SPA appends it to workload URLs.
WEB_CONSOLE_APPS_PUBLIC_PORT="${WEB_CONSOLE_APPS_PUBLIC_PORT:-}"
case "$WEB_CONSOLE_APPS_PUBLIC_PORT" in
  "") ;;
  *[!0-9]*)
    echo "WEB_CONSOLE_APPS_PUBLIC_PORT: '$WEB_CONSOLE_APPS_PUBLIC_PORT' must be a port number such as 8443" >&2
    exit 1
    ;;
esac

# Escapes backslashes and double quotes so operator-provided values (e.g. a
# redirect URI query param) can't break the generated JSON.
json_escape() {
  printf '%s' "$1" | sed -e 's/\\/\\\\/g' -e 's/"/\\"/g'
}

cat > "$CONFIG_PATH" <<EOF
{
  "hydraPublicUrl": "$(json_escape "$WEB_CONSOLE_HYDRA_PUBLIC_URL")",
  "hydraIssuer": "$(json_escape "$WEB_CONSOLE_HYDRA_ISSUER")",
  "hydraClientId": "$(json_escape "$WEB_CONSOLE_HYDRA_CLIENT_ID")",
  "redirectUri": "$(json_escape "$WEB_CONSOLE_REDIRECT_URI")",
  "apiBaseUrl": "$(json_escape "$WEB_CONSOLE_API_BASE_URL")",
  "appsPublicPort": "$(json_escape "$WEB_CONSOLE_APPS_PUBLIC_PORT")"
}
EOF

# Content-Security-Policy for the SPA (ADR-0101: the Console holds short-lived
# S3 credentials in page memory, so script sources and connect targets are
# pinned). It is enforced (it shipped as Report-Only first; a normal session in
# a real browser showed no violation before the switch). A new origin the SPA
# talks to (for example the public S3 endpoint) must be added to connect-src,
# or the browser blocks the request. nginx.conf
# includes this file in the HTML locations; /tmp is writable by the non-root
# user and the include must exist before nginx starts. nginx.conf always includes
# the default path; WEB_CONSOLE_CSP_PATH exists only so tests can write elsewhere.
CSP_PATH="${WEB_CONSOLE_CSP_PATH:-/tmp/csp.conf}"
CSP_CONNECT_SRC_EXTRA="${WEB_CONSOLE_CSP_CONNECT_SRC_EXTRA:-}"

# origin_of prints scheme://host[:port] of a URL, dropping any path.
origin_of() {
  printf '%s' "$1" | sed -e 's#^\(https\{0,1\}://[^/]*\).*#\1#'
}

# Every origin ends up inside an nginx directive and a CSP value, so accept only
# a plain http(s) origin: no path, wildcard, quote, semicolon or whitespace.
is_plain_origin() {
  printf '%s' "$1" | grep -Eq '^https?://[A-Za-z0-9.-]+(:[0-9]+)?$'
}

# require_origin exits unless the URL reduces to a plain http(s) origin, naming
# the variable it came from.
require_origin() {
  if ! is_plain_origin "$(origin_of "$2")"; then
    echo "$1: '$2' must be an http(s) URL such as https://hydra.example.com" >&2
    exit 1
  fi
}

require_origin WEB_CONSOLE_HYDRA_PUBLIC_URL "$WEB_CONSOLE_HYDRA_PUBLIC_URL"
CONNECT_SRC="'self' $(origin_of "$WEB_CONSOLE_HYDRA_PUBLIC_URL")"
case "$WEB_CONSOLE_API_BASE_URL" in
  "" | /*) ;; # same-origin (empty or a path): 'self' already covers it
  *)
    require_origin WEB_CONSOLE_API_BASE_URL "$WEB_CONSOLE_API_BASE_URL"
    CONNECT_SRC="$CONNECT_SRC $(origin_of "$WEB_CONSOLE_API_BASE_URL")"
    ;;
esac
# Word-split the list without letting a '*' expand into file names.
set -f
for origin in $CSP_CONNECT_SRC_EXTRA; do
  if ! is_plain_origin "$origin"; then
    echo "WEB_CONSOLE_CSP_CONNECT_SRC_EXTRA: '$origin' must be a plain http(s) origin such as https://s3.example.com" >&2
    exit 1
  fi
  CONNECT_SRC="$CONNECT_SRC $origin"
done
set +f

cat > "$CSP_PATH" <<EOF
add_header Content-Security-Policy "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self' data:; connect-src $CONNECT_SRC; object-src 'none'; base-uri 'self'; frame-ancestors 'none'" always;
EOF
