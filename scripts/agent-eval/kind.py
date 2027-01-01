"""What the agent evaluation needs from the Kind dev stack: tokens without a
person, the Project API, port-forwards and the rate limit counter.

Only for the local stack: every address is localhost, and login is accepted
through Hydra's admin API.
"""

import base64
import contextlib
import functools
import hashlib
import json
import os
import secrets
import socket
import subprocess
import threading
import time
import urllib.error
import urllib.parse
import urllib.request
from typing import Any, Iterator

GATEWAY = "http://localhost:8000"
MCP_URL = GATEWAY + "/"
MCP_HOST = "mcp.minerva.example"
HYDRA_PUBLIC = "http://localhost:4444"
HYDRA_ADMIN_PORT = 4445
METRICS_PORT = 18090
TIMEOUT_SECONDS = 30
# /iam/register is limited per address (10 a minute, 5 at once): one more is
# allowed every 6 seconds.
REGISTER_RETRY_SECONDS = 7
REGISTER_ATTEMPTS = 10

MCP_REDIRECT = "http://localhost:33418/callback"
MCP_SCOPE = "openid offline_access mcp:read mcp:write"
# Each agent of a subject keeps one registered client across runs: a user may
# only have so many (ADR-0165).
MCP_CLIENT_CACHE = os.path.expanduser("~/.cache/minerva-agent-eval/mcp-clients.json")
CONSOLE_CLIENT = ("web-console", GATEWAY + "/auth/callback", "openid offline_access")


class _NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args: Any, **kwargs: Any) -> None:
        return None


def _send(opener: urllib.request.OpenerDirector, url: str, data: bytes | None = None,
          method: str | None = None, content_type: str | None = None,
          cookies: dict[str, str] | None = None) -> tuple[int, str, str]:
    """Returns the status, the Location header and the body.

    cookies is kept by hand: Hydra's are Secure, and http.cookiejar would not
    send them back to the plain-HTTP localhost of the dev stack.
    """
    headers = {"Content-Type": content_type} if content_type else {}
    if cookies:
        headers["Cookie"] = "; ".join(f"{name}={value}" for name, value in cookies.items())
    request = urllib.request.Request(url, data=data, method=method, headers=headers)
    try:
        res = opener.open(request, timeout=TIMEOUT_SECONDS)
    except urllib.error.HTTPError as err:
        res = err
    if cookies is not None:
        for header in res.headers.get_all("Set-Cookie") or []:
            name, _, value = header.split(";")[0].partition("=")
            cookies[name] = value
    return res.status, res.headers.get("Location", ""), res.read().decode()


def _query(url: str, key: str) -> str:
    values = urllib.parse.parse_qs(urllib.parse.urlparse(url).query).get(key)
    if not values:
        raise RuntimeError(f"no {key} in the redirect to {url.split('?')[0] or '(nowhere)'}")
    return values[0]


def _token_request(form: dict[str, str]) -> dict[str, Any]:
    opener = urllib.request.build_opener()
    _, _, body = _send(opener, HYDRA_PUBLIC + "/oauth2/token", urllib.parse.urlencode(form).encode(),
                       content_type="application/x-www-form-urlencoded")
    token = json.loads(body)
    if "access_token" not in token:
        raise RuntimeError(f"token request failed: {token.get('error')}: {token.get('error_description')}")
    return {
        "client_id": form["client_id"],
        "access_token": token["access_token"],
        "refresh_token": token.get("refresh_token", ""),
        "issued_at": time.time(),
    }


class ClientRejected(RuntimeError):
    """Hydra or the consent page will not take this client."""


_cache_lock = threading.Lock()


def register_mcp_client() -> str:
    """Registers a public MCP client and returns its client_id."""
    opener = urllib.request.build_opener()
    request = json.dumps({"client_name": "minerva agent-eval", "redirect_uris": [MCP_REDIRECT]}).encode()
    for attempt in range(1, REGISTER_ATTEMPTS + 1):
        status, _, body = _send(
            opener, f"{GATEWAY}/iam/register", request, method="POST", content_type="application/json")
        if status != 429 or attempt == REGISTER_ATTEMPTS:
            break
        time.sleep(REGISTER_RETRY_SECONDS)
    if status != 201:
        raise RuntimeError(f"client registration failed: HTTP {status}: {body}")
    return json.loads(body)["client_id"]


def _cached_clients() -> dict[str, str]:
    try:
        with open(MCP_CLIENT_CACHE) as f:
            return json.load(f)
    except (OSError, ValueError):
        return {}


def mint_mcp(subject: str, agent: str = "", access: str = "write") -> dict[str, Any]:
    """Gets an MCP token for subject, registering a client for agent when the
    cached one is missing or no longer accepted."""
    key = f"{subject}/{agent}"
    cached = _cached_clients().get(key)
    if cached:
        try:
            return mint(subject, (cached, MCP_REDIRECT, MCP_SCOPE), access)
        except ClientRejected:
            pass
    client_id = register_mcp_client()
    token = mint(subject, (client_id, MCP_REDIRECT, MCP_SCOPE), access)
    with _cache_lock:
        os.makedirs(os.path.dirname(MCP_CLIENT_CACHE), exist_ok=True)
        write_token(MCP_CLIENT_CACHE, {**_cached_clients(), key: client_id})
    return token


def mint(subject: str, client: tuple[str, str, str], access: str = "write") -> dict[str, Any]:
    """Gets a token for subject. Only the login step is replaced; the consent
    page and the token issue are the real ones."""
    client_id, redirect, scope = client
    opener = urllib.request.build_opener(_NoRedirect)
    cookies: dict[str, str] = {}
    send = functools.partial(_send, opener, cookies=cookies)
    verifier = secrets.token_urlsafe(48)
    challenge = base64.urlsafe_b64encode(hashlib.sha256(verifier.encode()).digest()).rstrip(b"=").decode()
    params = {
        "client_id": client_id, "response_type": "code", "redirect_uri": redirect, "scope": scope,
        "state": secrets.token_urlsafe(16), "code_challenge": challenge, "code_challenge_method": "S256",
    }
    _, location, _ = send(f"{HYDRA_PUBLIC}/oauth2/auth?{urllib.parse.urlencode(params)}")

    if "login_challenge=" not in location:  # an unknown or removed client
        raise ClientRejected(f"authorization of client {client_id} was refused")

    accept = f"http://localhost:{HYDRA_ADMIN_PORT}/admin/oauth2/auth/requests/login/accept"
    _, _, body = send(
        f"{accept}?login_challenge={_query(location, 'login_challenge')}",
        json.dumps({"subject": subject}).encode(), method="PUT", content_type="application/json")
    _, location, _ = send(json.loads(body)["redirect_to"])

    consent = _query(location, "consent_challenge")
    status, location, _ = send(f"{GATEWAY}/iam/consent?consent_challenge={consent}")
    if "mcp:read" in scope.split():  # a third-party client gets the consent page
        status, location, _ = send(
            f"{GATEWAY}/iam/consent",
            urllib.parse.urlencode({"consent_challenge": consent, "access": access}).encode(),
            method="POST", content_type="application/x-www-form-urlencoded")
        if status != 303:
            raise ClientRejected(f"consent was not accepted: HTTP {status}")
    _, location, _ = send(location)

    return _token_request({
        "grant_type": "authorization_code", "client_id": client_id, "redirect_uri": redirect,
        "code": _query(location, "code"), "code_verifier": verifier,
    })


def mint_service_account(credentials_file: str) -> dict[str, Any]:
    """Gets an MCP token for a ServiceAccount with client_credentials, from a file
    holding the `client_id:` and `client_secret:` lines `rotate-key` prints."""
    values = {}
    with open(credentials_file) as f:
        for line in f:
            key, _, value = line.partition(":")
            values[key.strip()] = value.strip()
    basic = base64.b64encode(f'{urllib.parse.quote(values["client_id"], safe="")}:'
                             f'{urllib.parse.quote(values["client_secret"], safe="")}'.encode()).decode()
    form = urllib.parse.urlencode({
        "grant_type": "client_credentials", "audience": "minerva-mcp", "scope": "mcp:read mcp:write"}).encode()
    request = urllib.request.Request(HYDRA_PUBLIC + "/oauth2/token", form, {
        "Content-Type": "application/x-www-form-urlencoded", "Authorization": "Basic " + basic})
    try:
        with urllib.request.urlopen(request) as res:
            token = json.loads(res.read())
    except urllib.error.HTTPError as e:
        raise RuntimeError(f"service account token request failed: HTTP {e.code}: {e.read().decode()[:200]}") from e
    return {"client_id": values["client_id"], "access_token": token["access_token"],
            "refresh_token": "", "issued_at": time.time()}


def refresh(token: dict[str, Any]) -> dict[str, Any]:
    return _token_request({
        "grant_type": "refresh_token", "client_id": token["client_id"],
        "refresh_token": token["refresh_token"],
    })


def write_token(path: str, token: dict[str, Any]) -> None:
    descriptor = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(descriptor, "w") as f:
        json.dump(token, f)


def project_call(token: dict[str, Any], method: str, request: dict[str, Any]) -> dict[str, Any]:
    """Calls ProjectService over the Gateway with a first-party token."""
    call = urllib.request.Request(
        f"{GATEWAY}/paas.project.v1.ProjectService/{method}", json.dumps(request).encode(),
        {"Content-Type": "application/json", "Authorization": "Bearer " + token["access_token"]})
    with urllib.request.urlopen(call, timeout=TIMEOUT_SECONDS) as res:
        return json.load(res)


@contextlib.contextmanager
def port_forward(namespace: str, target: str, local_port: int, port: int) -> Iterator[None]:
    """Holds a kubectl port-forward open, and stops only that process."""
    process = subprocess.Popen(
        ["kubectl", "-n", namespace, "port-forward", target, f"{local_port}:{port}"],
        stdout=subprocess.DEVNULL, stderr=subprocess.PIPE, text=True)
    try:
        deadline = time.monotonic() + TIMEOUT_SECONDS
        while True:
            if process.poll() is not None:
                raise RuntimeError(f"port-forward to {namespace}/{target} failed: {process.stderr.read()}")
            with contextlib.suppress(OSError), socket.create_connection(("127.0.0.1", local_port), 1):
                break
            if time.monotonic() > deadline:
                raise RuntimeError(f"port-forward to {namespace}/{target} did not open")
            time.sleep(0.2)
        yield
    finally:
        process.terminate()
        process.wait()


def metrics_text() -> str:
    with urllib.request.urlopen(f"http://127.0.0.1:{METRICS_PORT}/metrics", timeout=TIMEOUT_SECONDS) as res:
        return res.read().decode()
