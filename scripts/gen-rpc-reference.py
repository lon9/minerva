#!/usr/bin/env python3
"""Regenerate the generated blocks of docs/guides/rpc-reference.md.

Run from anywhere: `python3 scripts/gen-rpc-reference.py` (or `--check` to fail when the doc is stale).
Only the text between the `<!-- BEGIN GENERATED:<name> -->` / `<!-- END GENERATED:<name> -->`
markers is rewritten; the hand-written sections (reading guide, findings) are left alone.

Sources (see the "Regenerating" section of the doc):
  proto/paas/**/*.proto   RPCs, streaming kind, (paas.mcp.v1.tool) annotation
  services/**             handler bodies -> authorization guard
  sdk/go/**               public wrapper methods that call each generated RPC client
  cli/**, cli-operator/** commands that call those wrapper methods

Authorization is classified heuristically from the handler body; RPCs whose guard is not visible
in the handler (delegated to a service layer, an interceptor, ...) are listed in OVERRIDES after
reading the code. A handler that matches nothing renders as `??` and makes the script exit 1, so a
new RPC cannot slip in unclassified.
"""
import collections
import glob
import os
import re
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
DOC = os.path.join(ROOT, "docs", "guides", "rpc-reference.md")
os.chdir(ROOT)

# ---------------------------------------------------------------- helpers


def read(path):
    with open(path, encoding="utf-8") as f:
        return f.read()


def go_files(*roots):
    out = []
    for root in roots:
        for dirpath, _, names in os.walk(root):
            if "node_modules" in dirpath:
                continue
            for n in names:
                if n.endswith(".go") and not n.endswith(("_test.go", ".pb.go", ".connect.go")):
                    out.append(os.path.join(dirpath, n))
    return out


def snake(s):
    return re.sub(r"(?<!^)(?=[A-Z])", "_", s).lower()


# ---------------------------------------------------------------- proto


def parse_protos():
    rpcs = []
    for path in sorted(glob.glob("proto/paas/**/*.proto", recursive=True)):
        text = read(path)
        pkg = re.search(r"^package\s+([\w.]+);", text, re.M).group(1)
        for sm in re.finditer(r"^service\s+(\w+)\s*\{", text, re.M):
            i, depth, j = sm.end(), 1, sm.end()
            while depth:
                depth += (text[j] == "{") - (text[j] == "}")
                j += 1
            body = text[i : j - 1]
            pat = r"rpc\s+(\w+)\s*\(\s*(stream\s+)?([\w.]+)\s*\)\s*returns\s*\(\s*(stream\s+)?([\w.]+)\s*\)\s*(\{|;)"
            for m in re.finditer(pat, body):
                opts = ""
                if m.group(6) == "{":
                    k, d = m.end(), 1
                    while d:
                        d += (body[k] == "{") - (body[k] == "}")
                        k += 1
                    opts = body[m.end() : k - 1]
                kind = "unary"
                if m.group(2) and m.group(4):
                    kind = "bidi"
                elif m.group(4):
                    kind = "server-stream"
                elif m.group(2):
                    kind = "client-stream"
                exposed = "paas.mcp.v1.tool" in opts and not re.search(r"exclude:\s*true", opts)
                rpcs.append(
                    dict(
                        pkg=pkg.split(".")[1],
                        svc=sm.group(1),
                        name=m.group(1),
                        req=m.group(3).split(".")[-1],
                        kind=kind,
                        mcp=exposed,
                        op_only=bool(re.search(r"operator_only:\s*true", opts)),
                        destructive=bool(re.search(r"destructive:\s*true", opts)),
                    )
                )
    return rpcs


# ---------------------------------------------------------------- handlers

# Files that call an RPC as a client (or test doubles) rather than serve it.
NOT_HANDLERS = re.compile(r"_client\.go$|orphan_finder|tag_deleter|organization_members\.go|/trigger/|nodeagent")
# When one proto package holds several services with the same RPC name, pick the file by service.
HANDLER_FILE = {
    "NotificationService": "query_server",
    "NotificationPlatformAdminService": "platform_server",
    "FunctionPlatformService": "platform_server",
}


def func_body(text, start):
    m = re.compile(r"\)\s*(?:\([^)]*\)|[\w*.\[\]]+)?\s*\{\n").search(text, start)
    i = m.end()
    j = text.find("\n}\n", i)
    return text[i : j if j > 0 else len(text)]


def find_handlers(rpcs):
    srcs = {p: read(p) for p in go_files("services", "cmd", "pkg")}
    for r in rpcs:
        r["body"] = ""
        want = HANDLER_FILE.get(r["svc"])
        for path, text in srcs.items():
            if not path.startswith("services/" + r["pkg"] + "/") or NOT_HANDLERS.search(path):
                continue
            if want and want not in path:
                continue
            for m in re.finditer(r"^func \((\w+) \*?(\w+)\) " + r["name"] + r"\(([^\n]*(?:\n[^\n{]*)?)", text, re.M):
                if r["req"] in m.group(3):
                    r["body"] += "\n" + func_body(text, m.start())


# ---------------------------------------------------------------- authorization

LABEL = {
    "self": "Only the authenticated caller themselves (the ID is taken from headers; request values are not trusted)",
    "org": "Organization membership/role (decided in the service layer)",
    "authn": "Authentication only (no additional authorization)",
    "ingest": "Local verification of a JWT with the ingest-only audience (`service_name` claim; ADR-0050)",
    "wi": "Verification of a projected ServiceAccount token (WorkloadIdentityBinding)",
    "internal": "No caller authorization (internal network boundary only; ADR-0012)",
    "trusted": "Trusted system service",
    "op": "Operator",
    "trusted_or_op_so": "Operator or trusted system service",
}
P = "perm"
T = "text"
# (service, rpc) -> (kind, detail). Guards that are not visible in the handler body.
OVERRIDES = {
    ("IamAdminService", "ListMcpClients"): (T, "Only the authenticated caller's own clients (no permission check; not an MCP tool)"),
    ("IamAdminService", "DeleteMcpClient"): (T, "Only the authenticated caller's own clients (no permission check; not an MCP tool)"),
    ("SecretService", "AccessSecretVersion"): (P, ["PermissionVersionsAccess"]),
    ("AiService", "CreateAiCredential"): (T, "IAM permission `ai.credentials.create` for PROJECT scope; Organization owner for ORGANIZATION scope (decided in the service layer)"),
    ("AiService", "UpdateAiCredential"): (T, "IAM permission `ai.credentials.update` for PROJECT scope; Organization owner for ORGANIZATION scope (decided in the service layer)"),
    ("AiService", "DeleteAiCredential"): (T, "IAM permission `ai.credentials.delete` for PROJECT scope; Organization owner for ORGANIZATION scope (decided in the service layer)"),
    ("AiService", "SetAiCredentialEnabled"): (T, "IAM permission `ai.credentials.update` for PROJECT scope; Organization owner for ORGANIZATION scope (decided in the service layer)"),
    ("AiService", "GetAiCredential"): (T, "IAM permission `ai.credentials.read` for PROJECT scope; Organization owner for ORGANIZATION scope (decided in the service layer)"),
    ("AiService", "ListAiCredentials"): (T, "IAM permission `ai.credentials.read` for PROJECT scope; Organization owner for ORGANIZATION scope (decided in the service layer)"),
    ("AiService", "VerifyAiCredential"): (T, "IAM permission `ai.credentials.update` for PROJECT scope; Organization owner for ORGANIZATION scope (decided in the service layer)"),
    ("AiService", "GetEffectiveAiCredential"): (P, ["PermissionUse"]),
    ("AiService", "AnalyzeFailure"): (P, ["PermissionUse"]),
    ("AiService", "Chat"): (P, ["PermissionUse"]),
    ("AiService", "DesignArchitecture"): (P, ["PermissionUse"]),
    ("AiService", "GetAiUsage"): (P, ["PermissionUsageRead"]),
    ("AiService", "GetAiRun"): (P, ["PermissionUse"]),
    ("ProjectService", "CreateEnvironment"): (T, "IAM permission `project.environments.create` (also `project.environments.delete` when `task_id` is given)"),
    ("ProjectService", "CloseTask"): (P, ["PermissionTaskDelete", "PermissionEnvironmentDelete"]),
    ("SecretPlatformService", "AccessSecretVersionOnBehalf"): (T, "Trusted system service (`config`). Checks IAM permission `secret.versions.access` with the forwarded user token"),
    ("WorkloadObservabilityService", "GetWorkloadLogs"): (P, ["PermissionLogsRead"]),
    ("WorkloadObservabilityService", "QueryWorkloadLogs"): (P, ["PermissionLogsRead"]),
    ("ApplicationService", "SuspendApplication"): (P, ["PermissionApplicationsUpdate"]),
    ("ApplicationService", "ResumeApplication"): (P, ["PermissionApplicationsUpdate"]),
    ("AuditService", "UpdateRetentionPolicy"): (P, ["PermissionRetentionPolicyUpdate"]),
    ("AuditIngestService", "RecordEvents"): ("ingest", None),
    ("NotificationIngestService", "PublishEvents"): ("ingest", None),
    ("IamAdminService", "GetCurrentUser"): ("self", None),
    ("IamAdminService", "ListUsers"): ("org", None),
    ("IamAdminService", "ListPermissions"): ("authn", None),
    ("IamAdminService", "ApproveAccessRequest"): (P, ["PermissionRoleBindingCreate"]),
    ("IamAdminService", "RejectAccessRequest"): (P, ["PermissionRoleBindingCreate"]),
    ("IamAdminService", "GetRole"): (T, "IAM permission `iam.roles.read` for project roles; authentication only for built-in roles"),
    ("IamAdminService", "ListRoles"): (T, "IAM permission `iam.roles.read` when project_id is given; authentication only when omitted (built-in role list)"),
    ("IamAdminService", "UpdateCustomRole"): (T, "IAM permission `iam.roles.update` (built-in roles are rejected in the service layer)"),
    ("IamAdminService", "DeleteCustomRole"): (T, "IAM permission `iam.roles.delete` (built-in roles are rejected in the service layer)"),
    ("IamPlatformAdminService", "WhoAmI"): ("self", None),
    ("IamWorkloadIdentityService", "ExchangeWorkloadIdentityToken"): ("wi", None),
    ("ManifestService", "PlanManifest"): (P, ["PermissionApply"]),
    ("ManifestService", "ApplyManifest"): (P, ["PermissionApply"]),
    ("MeteringService", "GetProjectUsage"): (P, ["PermissionUsageRead"]),
    ("MeteringService", "ListMeters"): (P, ["PermissionUsageRead"]),
    ("StorageService", "PutObject"): (P, ["PermissionObjectsWrite", "PermissionDataWrite"]),
    ("StorageService", "GetObject"): (P, ["PermissionObjectsRead", "PermissionDataRead"]),
    ("StorageService", "ListObjects"): (P, ["PermissionObjectsRead", "PermissionDataRead"]),
    ("StorageService", "GetStorageCredentials"): (P, ["PermissionDataRead", "PermissionDataWrite", "PermissionDataDelete"]),
    ("NotificationService", "ListNotifications"): ("self", None),
    ("NotificationService", "WatchNotifications"): ("self", None),
    ("NotificationService", "MarkAsRead"): ("self", None),
    ("NotificationService", "MarkAllAsRead"): ("self", None),
    ("NotificationService", "GetUnreadCount"): ("self", None),
    ("OrganizationService", "CreateOrganization"): ("authn", None),
    ("OrganizationService", "GetOrganization"): ("org", None),
    ("OrganizationService", "ListOrganizations"): ("org", None),
    ("OrganizationService", "AddMember"): ("org", None),
    ("OrganizationService", "RemoveMember"): ("org", None),
    ("OrganizationService", "ListMembers"): ("org", None),
    ("ProjectService", "CreateProject"): ("org", None),
    ("ProjectService", "ListProjects"): ("org", None),
    ("ServiceOperatorService", "DescribeCatalog"): ("trusted_or_op_so", None),
    ("ServiceOperatorService", "OnProjectServiceEnabled"): ("trusted", None),
    ("ServiceOperatorService", "OnProjectDeleted"): ("trusted", None),
    ("ServiceOperatorService", "OnTaskClosed"): ("trusted", None),
    ("ServiceOperatorService", "OnEnvironmentDeleted"): ("trusted", None),
    ("UsageSourceService", "ListSupportedMeters"): ("trusted", None),
    ("UsageSourceService", "GetSnapshot"): ("trusted", None),
    ("UsageSourceService", "GetIntervalUsage"): ("trusted", None),
    ("NotificationService", "CreateDestination"): (T, "IAM permission `notification.destinations.create`"),
    ("NotificationPlatformAdminService", "CreateDestination"): ("op", None),
    ("NotificationService", "UpdateDestination"): (T, "IAM permission `notification.destinations.update`"),
    ("NotificationPlatformAdminService", "UpdateDestination"): ("op", None),
    ("NotificationService", "DeleteDestination"): (T, "IAM permission `notification.destinations.delete`"),
    ("NotificationPlatformAdminService", "DeleteDestination"): ("op", None),
    ("NotificationService", "TestDestination"): (T, "IAM permission `notification.destinations.update`"),
    ("NotificationPlatformAdminService", "TestDestination"): ("op", None),
    ("NotificationService", "ListDestinations"): (T, "IAM permission `notification.destinations.read`"),
    ("NotificationPlatformAdminService", "ListDestinations"): ("op", None),
    ("NotificationService", "GetDestination"): (T, "IAM permission `notification.destinations.read`"),
    ("NotificationPlatformAdminService", "GetDestination"): ("op", None),
    ("MeteringService", "GetOrganizationProjectUsage"): (T, "Organization owner (decided in the service layer, because former members of a deleted Project lose their RoleBindings)"),
    ("PubSubService", "IssueCredentials"): (T, "IAM permission `pubsub.credentials.issuePublisher` / `pubsub.credentials.issueSubscriber` (the one matching the requested role)"),
    ("RegistryService", "DeleteRepository"): (T, "IAM permission `registry.repositories.delete` + not referenced by a running Release"),
    ("RegistryService", "DeleteTag"): (T, "IAM permission `registry.repositories.delete` + not referenced by a running Release"),
}


def load_permission_consts():
    consts = collections.defaultdict(set)
    for path in glob.glob("services/**/*.go", recursive=True) + glob.glob("pkg/**/*.go", recursive=True):
        if path.endswith("_test.go"):
            continue
        for m in re.finditer(r"\b(Permission\w+)\s*(?:string\s*)?=\s*\"([\w.\-]+)\"", read(path)):
            consts[(os.path.dirname(path).split("/")[1], m.group(1))].add(m.group(2))
    return consts


PERMISSION_CONSTS = load_permission_consts()


def permission_key(const, pkg):
    if const.startswith('"'):
        return const.strip('"')
    values = PERMISSION_CONSTS.get((pkg, const))
    if not values:  # defined in another service's package
        values = {v for (_, n), vs in PERMISSION_CONSTS.items() if n == const for v in vs}
    return "/".join(sorted(values)) if values else const + "?"


GUARD_CALL = re.compile(r"(?:\w+\.)?(?:require\w*|authorize\w*|check\w*|ensure\w*|verify\w*|Require\w*|Check\w*|permcheck\.\w+)\(")
PERM_CALL = re.compile(r"(?:requirePermission|\.require|authorize\w+|require\w*Perm\w*)\(([^()]*(?:\([^()]*\)[^()]*)*)\)")


def authorization(r):
    kind, detail = OVERRIDES.get((r["svc"], r["name"]), (None, None))
    if r["svc"] == "IamAuthzService":
        return LABEL["internal"]
    if kind == T:
        return detail
    if kind == P:
        return "IAM permission " + ", ".join("`%s`" % permission_key(c, r["pkg"]) for c in detail)
    if kind:
        return LABEL[kind]

    body = r["body"]
    calls = " ".join(GUARD_CALL.findall(body))
    keys = []
    for m in PERM_CALL.finditer(body):
        for const, literal in re.findall(r'\b(Permission\w+)\b|"([a-z][\w.\-]*\.[\w.\-]+)"', m.group(1)):
            k = permission_key(const or '"%s"' % literal, r["pkg"])
            if k not in keys:
                keys.append(k)
    parts = []
    if keys:
        parts.append("IAM permission " + ", ".join("`%s`" % k for k in keys))
    elif "CheckPermission" in calls:
        parts.append("The IAM Authz service itself (provider of permission decisions)")
    either = re.search(r"OperatorOrTrusted|requireIdentityProviders|requireDeletion\w+Operator|requireClusterAutomation", calls)
    if re.search(r"equireOperator(FromContext)?\(|requireClusterOperator\(", calls) and not re.search(r"OrTrusted", calls):
        parts.append("Operator")
    if either:
        parts.append("Operator or trusted system service")
    if re.search(r"RequireTrustedSystemService|requireTrustedSystemService|requireTrusted\(|requireService\(", calls) and not either:
        parts.append("Trusted system service")
    if "requireGrantable" in calls:
        parts.append("+ check of declared grantable roles")
    return re.sub(r" / \+ ", " + ", " / ".join(parts)) if parts else "??"


def category(svc):
    if svc.endswith(("PlatformService", "IngestService", "AuthzService", "ServiceOperatorService", "UsageSourceService", "WorkloadIdentityService")):
        return "internal"
    return "platform" if svc.endswith(("PlatformAdminService", "AiOperatorService")) else "tenant"


# ---------------------------------------------------------------- SDK / CLI


def link_sdk_and_cli(rpcs):
    sdk = {p: read(p) for p in go_files("sdk/go")}
    cli = {p: read(p) for p in go_files("cli", "cli-operator")}
    by_dir = collections.defaultdict(str)
    for p, t in sdk.items():
        by_dir[p.split("/")[2]] += t

    def enclosing(text, pos):
        ms = list(re.finditer(r"^func (?:\((\w+) \*?(\w+)\) )?(\w+)", text[:pos], re.M))
        return ms[-1].group(3) if ms else None

    for r in rpcs:
        r["sdk"], r["cli"] = [], set()
        for path, text in sdk.items():
            d = path.split("/")[2]
            if "/proto/paas/" + r["pkg"] + '/v1"' not in text:
                continue
            if not re.search(r"(?<![A-Za-z])(?:New)?" + r["svc"] + r"Client\b", by_dir[d]):
                continue
            for m in re.finditer(r"\." + r["name"] + r"\(", text):
                fn = enclosing(text, m.start())
                # An unexported caller is a helper, not a method of the SDK.
                if fn and fn[0].isupper() and (d, fn) not in r["sdk"]:
                    r["sdk"].append((d, fn))
        for d, fn in r["sdk"]:
            for path, text in cli.items():
                aliases = {m.group(1): m.group(2) for m in re.finditer(r'(\w+) "github.com/lon9/minerva/sdk/go/(\w+)"', text)}
                hit = any(
                    m.group(1).lower() == d or (d == "platformadmin" and m.group(1) == "PlatformAdmin")
                    for m in re.finditer(r"\.(\w+)\." + fn + r"\b", text)
                ) or any(
                    aliases.get(m.group(1), m.group(1)) == d for m in re.finditer(r"\(\*(\w+)\.Client\)\." + fn + r"\b", text)
                ) or (
                    # A command that holds the client in a local variable `c`.
                    re.search(r'"github.com/lon9/minerva/sdk/go/' + d + '"', text) is not None
                    and re.search(r"(?<![\w.])c\." + fn + r"\(", text) is not None
                )
                if hit:
                    r["cli"].add("operator" if path.startswith("cli-operator") else "minerva")


# ---------------------------------------------------------------- rendering

NAMES = {
    "ai": "AI", "application": "Application", "audit": "Audit Log", "build": "Build", "config": "Config",
    "database": "Database", "workspace": "Workspace", "function": "Function", "iam": "IAM", "kv": "KV", "manifest": "Manifest", "metering": "Metering",
    "notification": "Notification", "organization": "Organization", "project": "Project",
    "pubsub": "Pub/Sub", "registry": "Registry", "release": "Release", "routing": "Routing", "secret": "Secret",
    "serviceoperator": "ServiceOperator (common)", "storage": "Storage", "workloadobs": "Workload Observability",
}
CATEGORIES = [("tenant", "Tenant API"), ("platform", "Platform Admin API"), ("internal", "Internal service-to-service API")]
KIND_SUFFIX = {"unary": "", "server-stream": " (server stream)", "client-stream": " (client stream)", "bidi": " (bidi)"}


# Tool names the snake() rule gets wrong (acronyms, and one shortened name); the
# values are those in web/packages/docs-content/generated/mcp/*/index.json.
TOOL_NAMES = {
    "SeedIAMPermissions": "iam_platform_admin_seed_iam_permissions",
    "ListMemberPrincipalIDs": "organization_platform_admin_list_member_principal_ids",
    "ListOrganizationIDsForPrincipal": "organization_platform_admin_list_organization_ids_for_principal",
    "EnsurePlatformOrganizationMembership": "organization_platform_admin_ensure_platform_org_membership",
}


def tool_name(r):
    if r["name"] in TOOL_NAMES:
        return TOOL_NAMES[r["name"]]
    svc = r["svc"][:-7] if r["svc"].endswith("Service") else r["svc"]
    return snake(svc) + "_" + snake(r["name"])


def cell_mcp(r):
    if not r["mcp"]:
        return "—"
    s = "✅ `%s`" % tool_name(r)
    return s + (" ⚠" if r["destructive"] else "")


# Which client/binary/listener serves each category. The mapping is exact today (checked when this
# was written); a cell names the binary only when an RPC is reached through an unexpected one.
AUDIENCE = {
    "tenant": dict(sdk="SDK (tenant)", cli="CLI (`minerva`)", mcp="MCP (Tenant listener)", binary="minerva"),
    "platform": dict(sdk="SDK (operator)", cli="CLI (`minerva-operator`)", mcp="MCP (Operator listener)", binary="operator"),
    "internal": dict(sdk="SDK", cli="CLI", mcp="MCP", binary=None),
}


def table_header(cat):
    a = AUDIENCE[cat]
    return ["| RPC | Authorization | %s | %s | %s |" % (a["sdk"], a["cli"], a["mcp"]), "|---|---|---|---|---|"]


def render_row(r):
    sdk = "<br>".join("`%s.%s`" % x for x in sorted(r["sdk"])) or "—"
    expected = AUDIENCE[r["cat"]]["binary"]
    if not r["cli"]:
        cli = "—"
    elif expected and r["cli"] == {expected}:
        cli = "✅"
    else:
        cli = "✅ " + "/".join(sorted(r["cli"]))
    auth = r["auth"].replace("|", "\\|")
    return "| `%s`%s | %s | %s | %s | %s |" % (r["name"], KIND_SUFFIX[r["kind"]], auth, sdk, cli, cell_mcp(r))


def render_summary(rpcs):
    def counts(rs):
        return len(rs), sum(bool(r["sdk"]) for r in rs), sum(bool(r["cli"]) for r in rs), sum(r["mcp"] for r in rs)

    n, s, c, m = counts(rpcs)
    out = ["Of all %d RPCs: SDK %d, CLI %d, MCP %d." % (n, s, c, m), "",
           "| Category | Service | RPC | SDK | CLI | MCP |", "|---|---|--:|--:|--:|--:|"]
    for cat, title in CATEGORIES:
        for pkg in NAMES:
            rs = [r for r in rpcs if r["cat"] == cat and r["pkg"] == pkg]
            if rs:
                out.append("| %s | %s | %d | %d | %d | %d |" % (title, NAMES[pkg], *counts(rs)))
        out.append("| **%s total** | | **%d** | **%d** | **%d** | **%d** |" % (title, *counts([r for r in rpcs if r["cat"] == cat])))
    return "\n".join(out)


def render_tables(rpcs):
    desc = {
        "tenant": "For tenants. Through the public Gateway.",
        "platform": "For Operators / trusted system services. Through the internal entry point.",
        "internal": "Called between services, by nodes and by workloads. Human-facing CLI/SDK/MCP is generally unnecessary.",
    }
    out = []
    for cat, title in CATEGORIES:
        out.append("## %s\n\n%s\n" % (title, desc[cat]))
        for pkg in NAMES:
            svcs = collections.OrderedDict()
            for r in rpcs:
                if r["cat"] == cat and r["pkg"] == pkg:
                    svcs.setdefault(r["svc"], []).append(r)
            for svc, rs in svcs.items():
                out.append("### %s — `%s` (%d)\n" % (NAMES[pkg], svc, len(rs)))
                out.append("\n".join(table_header(cat) + [render_row(r) for r in rs]) + "\n")
    return "\n".join(out)


def splice(doc, name, content):
    pat = re.compile(r"(<!-- BEGIN GENERATED:%s -->\n).*?(\n<!-- END GENERATED:%s -->)" % (name, name), re.S)
    if not pat.search(doc):
        sys.exit("marker GENERATED:%s not found in %s" % (name, DOC))
    return pat.sub(lambda m: m.group(1) + content.rstrip("\n") + m.group(2), doc)


def main():
    rpcs = parse_protos()
    find_handlers(rpcs)
    link_sdk_and_cli(rpcs)
    for r in rpcs:
        r["auth"], r["cat"] = authorization(r), category(r["svc"])
    unclassified = ["%s.%s" % (r["svc"], r["name"]) for r in rpcs if "?" in r["auth"]]
    if unclassified:
        sys.exit("authorization not classified (add to OVERRIDES or teach authorization()): " + ", ".join(unclassified))

    old = read(DOC)
    new = splice(splice(old, "summary", render_summary(rpcs)), "tables", render_tables(rpcs))
    if "--check" in sys.argv:
        if new != old:
            sys.exit("%s is stale: run python3 scripts/gen-rpc-reference.py" % os.path.relpath(DOC, ROOT))
        return
    with open(DOC, "w", encoding="utf-8") as f:
        f.write(new)
    print("%d RPCs -> %s" % (len(rpcs), os.path.relpath(DOC, ROOT)))


if __name__ == "__main__":
    main()
