#!/usr/bin/env bash
# Runs, in order, every one-shot Operator bootstrap step README.md's "Local
# development (full stack)" section otherwise has you type by hand or click
# through Operator Console's /bootstrap, /trusted-system-services screens:
#
#   1. seed IAM's own permission catalog (bootstrap seed-iam-permissions)
#   2. create-or-find + trust IAM Admin's own ServiceAccount (ADR-0029's
#      dialServiceOperator identity), write its Hydra creds to .env
#   3. create-or-find + trust Project Service's ServiceAccount (ADR-0025),
#      write its Hydra creds to .env
#   4. create-or-find + trust Notification Service's ServiceAccount
#      (ADR-0025/ADR-0030), write its Hydra creds to .env, and mirror them
#      into NOTIFICATION_ADMIN_HYDRA_* too (cmd/notification-admin's
#      SendNotification publishes as the same ServiceAccount as
#      notification-worker, not a separate one). Unlike step 7 below this is
#      NOT optional: services/project.Service.CreateProject calls
#      notification-worker unconditionally and rolls back the new project if
#      that call fails, so every project creation is broken until this has
#      run at least once.
#   5. if step 2, 3, or 4 actually wrote a new credential, pause once for the
#      operator to bounce `make dev` (see the `wait_for_op` comment below for
#      why one batched restart replaces what used to be three separate
#      per-service `goreman run restart` calls - those never actually
#      applied a .env change anyway, since goreman only re-reads .env at its
#      own startup). Skipped, with no pause, when nothing changed (the common
#      re-run case).
#   6. pull Project Service's and Notification Service's permission/
#      predefined-role catalogs into IAM (trusted-system-services
#      init-catalog, ADR-0029) - needs steps 2-5 done, since this is
#      iam-admin dialing OUT to project-admin/notification-worker using its
#      own (now-current) creds. Notification Service's own pull also doubles
#      as this script's readiness check for notification-worker having come
#      back up after the restart in step 5 (wait_for_op already retries).
#   6b. grant notification-worker's own trusted ServiceAccount the
#       "iam.security.reviewer" RoleBinding on the internal Project too
#       (ADR-0057, bootstrap enable-internal-project-core-services) - the
#       internal Project (ADR-0025 Decision 1) never goes through
#       CreateProject, which is what step 4 otherwise relies on for every
#       other Project.
#   7. if audit-admin is reachable (opt-in via `make dev-up FEATURES=audit` +
#      `make dev FEATURES=audit`, docs/guides/RUNBOOK.md's "Audit Log Service" section):
#      create-or-find + trust Audit Log Service's ServiceAccount and pull its
#      catalog too (audit-admin holds no Hydra credentials of its own, so
#      unlike steps 2/3/5 this needs no .env write or restart). Skipped with
#      a message, not a failure, if audit-admin isn't running - it is
#      optional.
#
#   7b. if registry-admin is reachable: create-or-find + trust the registry
#      kubelet pull ServiceAccount, and rerun deploy/dev/cluster/zot.sh when the
#      kind nodes' containerd credential no longer matches .env (skipped when
#      they match or the kind cluster isn't up).
#   8. for each application execution platform admin service that is
#      reachable (application, build, release, config, workloadobs - opt-in,
#      they need a K8s cluster): create-or-find + trust its ServiceAccount,
#      write its Hydra creds and its Project/IAM wiring to .env (only keys not
#      already set), mirror build's into BUILD_CONTROLLER_HYDRA_*, and pull its
#      catalog. Skipped with a message when its listener isn't up; rerun after
#      starting it. The orchestrator's trusted ServiceAccount (for rollout/
#      deploy notifications) is bootstrapped unconditionally, next to
#      organization's, since it has no operator listener to wait for.
#
# Requires, once, before this script: `make dev-up`, `cp .env.example .env`
# (with real login provider values), `make dev`/`goreman start` running in
# another terminal, and `minerva-operator config profiles create` +
# `minerva-operator auth login` as IAM_ADMIN_BOOTSTRAP_OPERATOR_EMAIL - ADR-0025
# deliberately has no self-registration path, so a human must already be an
# authenticated Platform Operator before this script can do anything.
#
# Safe to re-run: every RPC it calls is already idempotent server-side
# (SeedIAMPermissions, CreateInternalServiceAccount's create-or-find, and
# RegisterTrustedSystemService's "blind idempotent INSERT" upsert) - the one
# exception is that a ServiceAccount's client_secret is only ever shown once,
# so on a second run against an already-bootstrapped .env this script leaves
# an existing non-placeholder secret alone instead of needlessly rotating it.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."

env_file=".env"
if [[ ! -f "$env_file" ]]; then
	echo "==> $env_file not found; run \`cp .env.example .env\` and fill in the login provider values first (see README.md)" >&2
	exit 1
fi

op() { go run ./cli-operator/cmd/minerva-operator "$@"; }

# Empty (not a failure) when KEY has no active line: the opt-in services' keys
# are commented out in .env.example, and set -e would otherwise abort here.
env_value() {
	{ grep -m1 "^${1}=" "$env_file" || true; } | cut -d= -f2-
}

set_env_var() {
	local key=$1 value=$2
	if grep -q "^${key}=" "$env_file"; then
		sed -i.bak "s|^${key}=.*|${key}=${value}|" "$env_file"
		rm -f "${env_file}.bak"
	elif grep -q "^# *${key}=" "$env_file"; then
		# Enable the first commented line (as .env.example ships it) in place
		# instead of appending a duplicate below it.
		sed -i.bak "0,/^# *${key}=/s|^# *${key}=.*|${key}=${value}|" "$env_file"
		rm -f "${env_file}.bak"
	else
		printf '%s=%s\n' "$key" "$value" >>"$env_file"
	fi
}

# set_env_default KEY VALUE: write VALUE only if KEY has no active value yet,
# so a hand-edited .env is never overwritten. A new value needs a make dev
# restart like a new credential.
set_env_default() {
	if [[ -z "$(env_value "$1")" ]]; then
		set_env_var "$1" "$2"
		credentials_changed=true
	fi
}

# bootstrap_service_account NAME ID_VAR SECRET_VAR: create-or-find NAME's
# internal ServiceAccount and obtain a usable client_secret for it, writing
# both ID_VAR/SECRET_VAR - unless ID_VAR's current .env value is already
# non-placeholder AND matches the hydra_client_id `service-accounts create`
# just reported for NAME, in which case it's left alone. The match check
# (not just "is it set") matters because `service-accounts create` is
# idempotent by NAME, not by ID_VAR's value: if the backing database was
# reset since .env was last written, NAME comes back as a brand new
# ServiceAccount with a different hydra_client_id, and .env's old value
# would otherwise silently keep pointing at a client Hydra no longer knows
# about (invalid_client at call time, with no indication why). A secret is
# rotated whenever one isn't already recoverable from this call, since
# CreateInternalServiceAccount never re-shows a secret for a NAME that
# already existed. Sets BSA_ID/BSA_CHANGED (globals, not stdout, so a caller
# doesn't have to fork a subshell just to learn whether a restart is needed
# later) rather than echoing the id, since a caller invoking this via
# `x=$(bootstrap_service_account ...)` would otherwise lose any other
# variable this function sets - command substitution runs in a subshell.
bootstrap_service_account() {
	local name=$1 id_var=$2 secret_var=$3
	local out id current client_id client_secret

	out=$(op service-accounts create --name="$name")
	echo "$out" >&2
	id=$(grep -oP '\(id \K[^)]+' <<<"$out" | head -1)
	if [[ -z "$id" ]]; then
		echo "==> couldn't parse ServiceAccount id from: $out" >&2
		exit 1
	fi
	client_id=$(grep -oP 'hydra_client_id:\s*\K\S+' <<<"$out")
	BSA_ID=$id

	current=$(env_value "$id_var")
	if [[ -n "$current" && "$current" != replace-with-* && "$current" == "$client_id" ]]; then
		echo "==> $id_var already set in $env_file and matches $name's current Hydra client; leaving its credentials alone" >&2
		BSA_CHANGED=false
		return
	fi
	if [[ -n "$current" && "$current" != replace-with-* ]]; then
		echo "==> $id_var in $env_file ($current) doesn't match $name's actual Hydra client ($client_id) - .env is stale, likely from a database reset since it was last written; reissuing" >&2
	fi
	client_secret=$(grep -oP 'client_secret:\s*\K\S+' <<<"$out")
	if [[ -z "$client_secret" ]]; then
		echo "==> $name's ServiceAccount already existed with no recoverable secret; rotating" >&2
		out=$(op service-accounts rotate-secret "$id")
		echo "$out" >&2
		client_id=$(grep -oP 'hydra_client_id:\s*\K\S+' <<<"$out")
		client_secret=$(grep -oP 'client_secret:\s*\K\S+' <<<"$out")
	fi
	set_env_var "$id_var" "$client_id"
	set_env_var "$secret_var" "$client_secret"
	BSA_CHANGED=true
}

echo "==> seeding IAM's own permission catalog"
op bootstrap seed-iam-permissions

# wait_for_op DESCRIPTION ARGS...: retries `op ARGS...` every 2s (up to 5
# attempts) until it succeeds. `goreman run restart` returns as soon as it
# has signaled the process; the air-wrapped Go binary still has to rebuild
# and re-listen before it can actually answer an RPC, so every call
# immediately after a restart races against that rebuild. On final failure
# this prints the actual last error instead of assuming it's that rebuild
# race - e.g. an "invalid_client" here means the process came back up with
# stale Hydra creds, not that it's still rebuilding: `goreman run restart`
# reuses the environment `goreman start` captured once at its own startup
# and never re-reads .env, so a .env edit (like this script rotating a
# secret) only takes effect after `make dev` itself is stopped and rerun.
wait_for_op() {
	local desc=$1
	shift
	local attempts=0 out
	until out=$(op "$@" 2>&1); do
		attempts=$((attempts + 1))
		if ((attempts >= 5)); then
			echo "==> $desc kept failing:" >&2
			sed 's/^/    /' <<<"$out" >&2
			if [[ "$out" == *invalid_client* ]]; then
				echo "==> that's an OAuth2 invalid_client error, not an air rebuild race: goreman only re-reads .env when \`make dev\` itself (re)starts, so it's still running with the credentials .env had before this script edited it. Stop \`make dev\` (Ctrl+C) and start it again, then rerun this script." >&2
			else
				echo "==> it may still be rebuilding under air; rerun this script once \`make dev\`'s panes look stable" >&2
			fi
			return 1
		fi
		echo "    retrying in 2s ($desc may still be restarting)..." >&2
		sleep 2
	done
}

# credentials_changed: set true below if any of iam-admin/project-admin/
# notification-service actually got a new Hydra credential written to .env
# this run, so the single `make dev` restart pause further down only fires
# when there's actually something for it to pick up.
credentials_changed=false

# Docker/WSL2 restarts make kind re-publish the API server on a new host port, leaving
# the kubeconfig pointing at a dead one: every kubectl below (zot.sh, the apps CA sync) and
# the *-forward processes then fail with "connection refused". Re-export it when the
# kind cluster exists but the current kubeconfig can't reach it.
dev_cluster_name="${DEV_CLUSTER_NAME:-minerva-dev}"
if command -v kind >/dev/null 2>&1 && kind get clusters 2>/dev/null | grep -qx "$dev_cluster_name" &&
	! kubectl --request-timeout=5s get --raw /readyz >/dev/null 2>&1; then
	echo "==> kubeconfig cannot reach kind cluster $dev_cluster_name; re-exporting it"
	kind export kubeconfig --name "$dev_cluster_name" ${KUBECONFIG:+--kubeconfig "${KUBECONFIG%%:*}"}
fi

# ADR-0100: IAM masks the permissions of every OPT_IN service a Project has not
# enabled, and learns which services a Project has enabled only over NATS
# (Project Service publishes, IAM Admin subscribes). With either URL unset,
# every OPT_IN service stays masked for every Project. `make dev-up` starts the
# NATS on this address.
set_env_default IAM_ADMIN_NATS_URL "nats://localhost:4222"
set_env_default PROJECT_ADMIN_NATS_URL "nats://localhost:4222"

echo "==> bootstrapping IAM Admin's own trusted ServiceAccount (ADR-0029 dialServiceOperator identity)"
bootstrap_service_account iam-admin IAM_ADMIN_HYDRA_CLIENT_ID IAM_ADMIN_HYDRA_CLIENT_SECRET
iam_admin_sa_id=$BSA_ID
[[ $BSA_CHANGED == true ]] && credentials_changed=true
# --service-name=iam populates the Hydra token hook's service_name claim
# (services/iam/admin/hydralogin/token_hook_handler.go), which ADR-0050 requires
# (together with trusted_system_service=true) before audit-writer's
# ingest auth interceptor (services/audit/auth.go) accepts iam-admin's audit events;
# it must equal cmd/iam-admin/main.go's AuditSourceService exactly (default "iam" -
# IAM_ADMIN_AUDIT_SOURCE_SERVICE in .env, cmd/iam-admin/config.go's
# defaultAuditSourceService), since audit-writer also binds it to source_service
# (services/audit/auth.go's countForeignSources). Omitting --service-name leaves the
# claim unset and iam-admin's audit ingest calls fail PermissionDenied "caller is not
# a trusted system service"; a mismatched value instead fails PermissionDenied
# "source_service does not match the authenticated service".
#
# --operator-endpoint makes IAM a service like any other (ADR-0075): iam-admin
# serves ServiceOperatorService (DescribeCatalog, OnProjectDeleted) on its
# internal platform listener, reached through deploy/dev/traefik/local/
# service-operator-routers.yml's "iam-operator.localtest.me" router. The
# lifecycle it declares (ALWAYS_ON, handles_project_deletion) is pulled in by
# the init-catalog step below, so IAM becomes the last stage of the Project
# deletion cascade.
op trusted-system-services register \
	--service-account="$iam_admin_sa_id" \
	--service-name=iam \
	--operator-endpoint=iam-operator.localtest.me:8001

echo "==> bootstrapping Project Service's trusted ServiceAccount (ADR-0025)"
bootstrap_service_account project-service PROJECT_ADMIN_HYDRA_CLIENT_ID PROJECT_ADMIN_HYDRA_CLIENT_SECRET
project_sa_id=$BSA_ID
[[ $BSA_CHANGED == true ]] && credentials_changed=true
# Host must be "project-operator.localtest.me" (a public wildcard DNS name
# resolving to 127.0.0.1, no /etc/hosts edit needed), matching
# deploy/dev/traefik/local/service-operator-routers.yml's Host(...) router - see
# that file's header comment for why Project gets its own host here too,
# same as Audit/Notification below, instead of the path-only fallback router
# production keeps for it.
op trusted-system-services register \
	--service-account="$project_sa_id" \
	--service-name=project \
	--operator-endpoint=project-operator.localtest.me:8001

echo "==> bootstrapping Notification Service's trusted ServiceAccount (ADR-0025/ADR-0030)"
bootstrap_service_account notification-service NOTIFICATION_WORKER_HYDRA_CLIENT_ID NOTIFICATION_WORKER_HYDRA_CLIENT_SECRET
notification_sa_id=$BSA_ID
[[ $BSA_CHANGED == true ]] && credentials_changed=true
# --service-group puts the ServiceAccount into the service's group in the internal
# Project (ADR-0098): the RoleBindings the service grants itself on a Project
# (OnProjectServiceEnabled -> GrantRoleToServiceGroup) name that group, and IAM
# refuses the grant for a ServiceAccount that belongs to no service. The same flag
# is on the application/build/release/config/workloadobs and audit registrations.
# Host must be "notification-operator.localtest.me", distinct from Project's
# and Audit's own *-operator.localtest.me hosts above/below - registering
# the wrong one would silently register Notification's catalog under the
# wrong backend (deploy/dev/traefik/local/service-operator-routers.yml).
op trusted-system-services register \
	--service-account="$notification_sa_id" \
	--service-name=notification \
	--service-group=notification \
	--operator-endpoint=notification-operator.localtest.me:8001

# notification-admin's own publish calls (SendNotification,
# cmd/notification-admin/config.go) are deliberately authenticated as the
# *same* trusted ServiceAccount as notification-worker, not a separate one -
# mirror whatever bootstrap_service_account just wrote/left alone above so
# the two processes' credentials can never drift apart.
for pair in \
	"NOTIFICATION_ADMIN_HYDRA_TOKEN_URL:$(env_value NOTIFICATION_WORKER_HYDRA_TOKEN_URL)" \
	"NOTIFICATION_ADMIN_HYDRA_CLIENT_ID:$(env_value NOTIFICATION_WORKER_HYDRA_CLIENT_ID)" \
	"NOTIFICATION_ADMIN_HYDRA_CLIENT_SECRET:$(env_value NOTIFICATION_WORKER_HYDRA_CLIENT_SECRET)"; do
	key=${pair%%:*}
	value=${pair#*:}
	if [[ "$(env_value "$key")" != "$value" ]]; then
		set_env_var "$key" "$value"
		credentials_changed=true
	fi
done

echo "==> bootstrapping Organization Service's trusted ServiceAccount (ADR-0050/0058)"
# organization-admin is always on (CreateProject depends on it) but needs no
# credentials unless it records audit events or publishes notifications, both
# of which dial as a trusted system service with its own Hydra client.
# --service-name=organization populates the service_name claim audit-writer's
# ingest auth requires (ADR-0050); it must equal
# ORGANIZATION_ADMIN_AUDIT_SOURCE_SERVICE (default "organization"). Like the
# registry kubelet ServiceAccount below it serves no ServiceOperatorService, so
# it is registered without --operator-endpoint and never joins the catalog or
# the Project deletion cascade. The audit/notification addresses are enabled
# here, not in .env.example, because organization-admin refuses to start with
# an address set and no Hydra client; a new value needs a make dev restart.
bootstrap_service_account organization-service ORGANIZATION_ADMIN_HYDRA_CLIENT_ID ORGANIZATION_ADMIN_HYDRA_CLIENT_SECRET
[[ $BSA_CHANGED == true ]] && credentials_changed=true
organization_sa_id=$BSA_ID
set_env_default ORGANIZATION_ADMIN_HYDRA_TOKEN_URL "http://localhost:4444/oauth2/token"
set_env_default ORGANIZATION_ADMIN_IAM_PLATFORM_ADDR "localhost:8083"
set_env_default ORGANIZATION_ADMIN_AUDIT_WRITER_ADDR "localhost:9096"
set_env_default ORGANIZATION_ADMIN_AUDIT_SOURCE_SERVICE "organization"
set_env_default ORGANIZATION_ADMIN_NOTIFICATION_WORKER_ADDR "localhost:9097"
set_env_default ORGANIZATION_ADMIN_NOTIFICATION_SOURCE_SERVICE "organization"
op trusted-system-services register \
	--service-account="$organization_sa_id" \
	--service-name=organization

# The Orchestrator publishes release.rollout_*, function.deployed/failed and
# database.* to notification-worker. Publishing is off unless
# ORCHESTRATOR_NOTIFICATION_WORKER_ADDR is set, and ingest requires the
# authenticated service_name to equal the source service, so it needs its own
# trusted ServiceAccount. Like organization it serves no ServiceOperatorService
# and is registered without --operator-endpoint. Restart the orchestrator after
# a new value.
bootstrap_service_account orchestrator-service ORCHESTRATOR_HYDRA_CLIENT_ID ORCHESTRATOR_HYDRA_CLIENT_SECRET
[[ $BSA_CHANGED == true ]] && credentials_changed=true
orchestrator_sa_id=$BSA_ID
set_env_default ORCHESTRATOR_HYDRA_TOKEN_URL "http://localhost:4444/oauth2/token"
set_env_default ORCHESTRATOR_NOTIFICATION_WORKER_ADDR "localhost:9097"
set_env_default ORCHESTRATOR_NOTIFICATION_SOURCE_SERVICE "orchestrator"
op trusted-system-services register \
	--service-account="$orchestrator_sa_id" \
	--service-name=orchestrator

# storage_admin_reachable: true if something is listening on storage-admin's
# internal listener (STORAGE_ADMIN_SERVICE_OPERATOR_HTTP_ADDR, :8102 by
# default - ServiceOperatorService and StoragePlatformAdminService live
# there, never on the public listener). storage-admin is opt-in like
# audit-admin (Procfile: it needs a K8s cluster), so this step must not fail
# the whole script when it isn't running.
storage_admin_reachable() {
	(exec 3<>/dev/tcp/127.0.0.1/8102) 2>/dev/null
}

storage_bootstrapped=false
if storage_admin_reachable; then
	echo "==> bootstrapping Storage Service's trusted ServiceAccount (ADR-0025/0029/0050)"
	# Unlike audit-admin, storage-admin dials audit-writer (and, once wired,
	# notification-worker) as a trusted system service with its own Hydra
	# client, so it needs .env credentials and a make dev restart like
	# project-admin. --service-name=storage populates the service_name claim
	# audit-writer's ingest auth requires (ADR-0050); it must equal
	# STORAGE_ADMIN_AUDIT_SOURCE_SERVICE (default "storage").
	bootstrap_service_account storage-service STORAGE_ADMIN_HYDRA_CLIENT_ID STORAGE_ADMIN_HYDRA_CLIENT_SECRET
	storage_sa_id=$BSA_ID
	[[ $BSA_CHANGED == true ]] && credentials_changed=true
	# Host must be "storage-operator.localtest.me", distinct from the other
	# services' *-operator.localtest.me hosts: deploy/dev/traefik/local/service-operator-routers.yml.
	op trusted-system-services register \
		--service-account="$storage_sa_id" \
		--service-name=storage \
		--operator-endpoint=storage-operator.localtest.me:8001
	# storage-admin and storage-controller publish notifications as the same
	# Storage ServiceAccount (source service "storage"), so the controller
	# mirrors storage-admin's Hydra client rather than getting its own.
	set_env_default STORAGE_ADMIN_HYDRA_TOKEN_URL "http://localhost:4444/oauth2/token"
	set_env_default STORAGE_ADMIN_NOTIFICATION_WORKER_ADDR "localhost:9097"
	set_env_default STORAGE_ADMIN_NOTIFICATION_SOURCE_SERVICE "storage"
	set_env_default STORAGE_CONTROLLER_NOTIFICATION_WORKER_ADDR "localhost:9097"
	set_env_default STORAGE_CONTROLLER_NOTIFICATION_SOURCE_SERVICE "storage"
	for pair in \
		"STORAGE_CONTROLLER_HYDRA_TOKEN_URL:$(env_value STORAGE_ADMIN_HYDRA_TOKEN_URL)" \
		"STORAGE_CONTROLLER_HYDRA_CLIENT_ID:$(env_value STORAGE_ADMIN_HYDRA_CLIENT_ID)" \
		"STORAGE_CONTROLLER_HYDRA_CLIENT_SECRET:$(env_value STORAGE_ADMIN_HYDRA_CLIENT_SECRET)"; do
		key=${pair%%:*}
		value=${pair#*:}
		if [[ "$(env_value "$key")" != "$value" ]]; then
			set_env_var "$key" "$value"
			credentials_changed=true
		fi
	done
	storage_bootstrapped=true
fi

# registry_admin_reachable: true if something is listening on registry-admin's
# internal listener (REGISTRY_ADMIN_SERVICE_OPERATOR_HTTP_ADDR, :8104 by
# default - ServiceOperatorService lives there, never on the token endpoint's
# :8103). registry-admin is opt-in (Procfile), so this must not fail the
# whole script when it isn't running.
registry_admin_reachable() {
	(exec 3<>/dev/tcp/127.0.0.1/8104) 2>/dev/null
}

registry_bootstrapped=false
if registry_admin_reachable; then
	echo "==> bootstrapping Container Registry's trusted ServiceAccount (ADR-0025/0029/0050)"
	# registry-admin dials audit-writer as a trusted system service with its own
	# Hydra client. --service-name=registry populates the service_name claim
	# audit-writer's ingest auth requires (ADR-0050); it must equal
	# REGISTRY_ADMIN_AUDIT_SOURCE_SERVICE (default "registry").
	bootstrap_service_account registry-service REGISTRY_ADMIN_HYDRA_CLIENT_ID REGISTRY_ADMIN_HYDRA_CLIENT_SECRET
	registry_sa_id=$BSA_ID
	[[ $BSA_CHANGED == true ]] && credentials_changed=true
	# Needed as soon as REGISTRY_ADMIN_KUBELET_ENABLED is set below (config.go
	# requires the token URL with the client id/secret).
	set_env_default REGISTRY_ADMIN_HYDRA_TOKEN_URL "http://localhost:4444/oauth2/token"
	# --service-group: registry-admin grants its roles to the group when a Project enables it (ADR-0098);
	# without one that fails, and so does enabling build, which depends on registry.
	# Host must be "registry-operator.localtest.me": deploy/dev/traefik/local/service-operator-routers.yml.
	op trusted-system-services register \
		--service-account="$registry_sa_id" \
		--service-name=registry \
		--service-group=registry \
		--operator-endpoint=registry-operator.localtest.me:8001
	registry_bootstrapped=true

	# Kubelet pulls authenticate with the Pod's own ServiceAccount token (ADR-0132): the nodes'
	# credential provider (deploy/dev/cluster/credential-provider.sh) presents it and
	# registry-admin has iam-admin's ResolveProjectAgent verify it, so no static pull
	# credential is created here. registry-admin only needs the address (Traefik internal).
	if [[ -z "$(env_value REGISTRY_ADMIN_IAM_PLATFORM_ADMIN_ADDR)" ]]; then
		set_env_var REGISTRY_ADMIN_IAM_PLATFORM_ADMIN_ADDR localhost:8001
		credentials_changed=true
	fi
fi

# Application execution platform (docs/design/application-execution-design.md): the
# opt-in admin services that need a K8s cluster (Procfile). Each one is only
# bootstrapped when its ServiceOperatorService listener is up, so a plain
# `make dev` run skips all of them. They share one shape - a trusted
# ServiceAccount whose Hydra client the process authenticates as, registered
# under its service_name with a *-operator.localtest.me operator endpoint
# (deploy/dev/traefik/local/service-operator-routers.yml) - so one helper covers them.
exec_bootstrapped=()

port_reachable() {
	(exec 3<>/dev/tcp/127.0.0.1/"$1") 2>/dev/null
}

# bootstrap_exec_service PORT SERVICE ENV_PREFIX LABEL [ENV_SUFFIX=VALUE...]:
# PORT is SERVICE's ServiceOperatorService listener. The ServiceAccount is
# named <SERVICE>-service. Optional trailing pairs are the local wiring the
# service requires (Project/IAM addresses), written only when unset. Local
# addresses are Traefik's web (:8000, Project's tenant API) and internal
# (:8001, IamPlatformAdminService) entryPoints.
bootstrap_exec_service() {
	local port=$1 service=$2 prefix=$3 label=$4
	shift 4
	if ! port_reachable "$port"; then
		echo "==> skipping $label (its :$port isn't reachable - start it with \`goreman start \$(DEV_PROCS) $service-admin\` (needs KUBECONFIG) first if you want it, then rerun this script)"
		return
	fi
	echo "==> bootstrapping $label's trusted ServiceAccount (ADR-0025/0029/0050)"
	bootstrap_service_account "$service-service" "${prefix}_HYDRA_CLIENT_ID" "${prefix}_HYDRA_CLIENT_SECRET"
	[[ $BSA_CHANGED == true ]] && credentials_changed=true
	set_env_default "${prefix}_HYDRA_TOKEN_URL" "http://localhost:4444/oauth2/token"
	local pair
	for pair in "$@"; do
		set_env_default "${prefix}_${pair%%=*}" "${pair#*=}"
	done
	op trusted-system-services register \
		--service-account="$BSA_ID" \
		--service-name="$service" \
		--service-group="$service" \
		--operator-endpoint="$service-operator.localtest.me:8001"
	exec_bootstrapped+=("$service")
}

wiring=(PROJECT_ADDR=localhost:8000 IAM_PLATFORM_ADMIN_ADDR=localhost:8001)
bootstrap_exec_service 8096 application APPLICATION_ADMIN "Application Service" "${wiring[@]}"
bootstrap_exec_service 8098 build BUILD_ADMIN "Build Service" "${wiring[@]}"
bootstrap_exec_service 8100 release RELEASE_ADMIN "Release Service" "${wiring[@]}"
bootstrap_exec_service 8116 function FUNCTION_ADMIN "Function Service" "${wiring[@]}"
bootstrap_exec_service 8120 database DATABASE_ADMIN "Database Service" "${wiring[@]}" STORAGE_PLATFORM_ADMIN_ADDR=localhost:8001
bootstrap_exec_service 8129 kv KV_ADMIN "KV Service" "${wiring[@]}"
bootstrap_exec_service 8133 workspace WORKSPACE_ADMIN "Workspace Service" "${wiring[@]}" PROJECT_PLATFORM_ADMIN_ADDR=localhost:8001
bootstrap_exec_service 8107 config CONFIG_ADMIN "Config Service" "${wiring[@]}"
bootstrap_exec_service 8112 routing ROUTING_ADMIN "Routing Service" "${wiring[@]}" NOTIFICATION_WORKER_ADDR=localhost:9097
bootstrap_exec_service 8114 pubsub PUBSUB_ADMIN "PubSub Service" NOTIFICATION_WORKER_ADDR=localhost:9097
bootstrap_exec_service 8110 workloadobs WORKLOADOBS_ADMIN "Workload Observability Service" "${wiring[@]}"
# Metering Service (ADR-0123): the registered service_name must be "metering", the only caller the
# usage sources let in. It reads each source's UsageSourceService through Traefik's internal
# entryPoint by Host (deploy/dev/traefik/local/usage-source-routers.yml), and resolves a Project's
# Organization through ProjectPlatformAdminService on the same entryPoint.
bootstrap_exec_service 8124 metering METERING_ADMIN "Metering Service" PROJECT_PLATFORM_ADMIN_ADDR=localhost:8001 ORGANIZATION_PLATFORM_ADMIN_ADDR=localhost:8094 \
	WORKLOADOBS_USAGE_ADDR=workloadobs-usage.localtest.me:8001 BUILD_USAGE_ADDR=build-usage.localtest.me:8001 \
	REGISTRY_USAGE_ADDR=registry-usage.localtest.me:8001 STORAGE_USAGE_ADDR=storage-usage.localtest.me:8001 \
	DATABASE_USAGE_ADDR=database-usage.localtest.me:8001 APPLICATION_USAGE_ADDR=application-usage.localtest.me:8001

# AI Service (ADR-0128): the registered service_name must be "ai" (audit-writer compares it
# exactly). Its Organization-role lookups go straight to organization-admin's :8094 and its
# Project -> Organization lookups through Traefik's internal entryPoint.
bootstrap_exec_service 8126 ai AI_ADMIN "AI Service" ORGANIZATION_PLATFORM_ADDR=localhost:8094 PROJECT_PLATFORM_ADMIN_ADDR=localhost:8001
# Secret Service (ADR-0153): the registered service_name must be "secret" (audit-writer compares it
# exactly). Its credential is used only to send audit events.
bootstrap_exec_service 8131 secret SECRET_ADMIN "Secret Service"

# Manifest Service (ADR-0179): the registered service_name must be "manifest". Its credential sends
# audit events and asks who owns an Organization and which one a Project is in.
bootstrap_exec_service 8135 manifest MANIFEST_ADMIN "Manifest Service" ORGANIZATION_PLATFORM_ADMIN_ADDR=localhost:8094 PROJECT_PLATFORM_ADMIN_ADDR=localhost:8001

# function-trigger-dispatcher authenticates as the same Function Service ServiceAccount as
# function-admin (one per service; both are in service group "function", which is what the
# pubsub.subscriber role granted at enablement reaches). It calls pubsub-admin's tenant API through
# the gateway, and sends Function calls to fn-internal-forward (Procfile) because a Function's
# in-cluster name does not resolve on the host.
if [[ " ${exec_bootstrapped[*]} " == *" function "* ]]; then
	for pair in \
		"FUNCTION_TRIGGER_DISPATCHER_PUBSUB_ADDR:localhost:8000" \
		"FUNCTION_TRIGGER_DISPATCHER_CALL_ADDR:localhost:9080" \
		"FUNCTION_TRIGGER_DISPATCHER_HYDRA_TOKEN_URL:$(env_value FUNCTION_ADMIN_HYDRA_TOKEN_URL)" \
		"FUNCTION_TRIGGER_DISPATCHER_HYDRA_CLIENT_ID:$(env_value FUNCTION_ADMIN_HYDRA_CLIENT_ID)" \
		"FUNCTION_TRIGGER_DISPATCHER_HYDRA_CLIENT_SECRET:$(env_value FUNCTION_ADMIN_HYDRA_CLIENT_SECRET)"; do
		key=${pair%%:*}
		value=${pair#*:}
		if [[ "$(env_value "$key")" != "$value" ]]; then
			set_env_var "$key" "$value"
			credentials_changed=true
		fi
	done
fi

# application-webhook records its webhook Builds to audit-writer as the same Application Service
# ServiceAccount as application-admin (one per service; audit-writer compares the registered
# service_name, "application", with the source_service exactly).
if [[ " ${exec_bootstrapped[*]} " == *" application "* ]]; then
	for pair in \
		"APPLICATION_WEBHOOK_AUDIT_WRITER_ADDR:localhost:9096" \
		"APPLICATION_WEBHOOK_AUDIT_SOURCE_SERVICE:application" \
		"APPLICATION_WEBHOOK_HYDRA_TOKEN_URL:$(env_value APPLICATION_ADMIN_HYDRA_TOKEN_URL)" \
		"APPLICATION_WEBHOOK_HYDRA_CLIENT_ID:$(env_value APPLICATION_ADMIN_HYDRA_CLIENT_ID)" \
		"APPLICATION_WEBHOOK_HYDRA_CLIENT_SECRET:$(env_value APPLICATION_ADMIN_HYDRA_CLIENT_SECRET)"; do
		key=${pair%%:*}
		value=${pair#*:}
		if [[ "$(env_value "$key")" != "$value" ]]; then
			set_env_var "$key" "$value"
			credentials_changed=true
		fi
	done
fi

# build-controller authenticates as the same Build Service ServiceAccount as
# build-admin (one per service), for its registry push token and log archive.
# The log archive is all-or-none (five settings), so the Storage address and the
# SeaweedFS S3 endpoint that `make dev FEATURES=application` exposes are set alongside the Hydra client.
# build-admin reads the archive back (GetBuildLogs), so it gets the same pair.
# (The token endpoint URL/service and registry host come from
# deploy/dev/cluster/zot.sh; build-controller treats the four
# BUILD_CONTROLLER_REGISTRY_TOKEN_* settings as all-or-none.)
if [[ " ${exec_bootstrapped[*]} " == *" build "* ]]; then
	for pair in \
		"BUILD_ADMIN_STORAGE_PLATFORM_ADMIN_ADDR:localhost:8001" \
		"BUILD_ADMIN_LOGS_S3_ENDPOINT:http://localhost:8333" \
		"BUILD_CONTROLLER_STORAGE_PLATFORM_ADMIN_ADDR:localhost:8001" \
		"BUILD_CONTROLLER_LOGS_S3_ENDPOINT:http://localhost:8333" \
		"BUILD_CONTROLLER_HYDRA_TOKEN_URL:$(env_value BUILD_ADMIN_HYDRA_TOKEN_URL)" \
		"BUILD_CONTROLLER_HYDRA_CLIENT_ID:$(env_value BUILD_ADMIN_HYDRA_CLIENT_ID)" \
		"BUILD_CONTROLLER_HYDRA_CLIENT_SECRET:$(env_value BUILD_ADMIN_HYDRA_CLIENT_SECRET)" \
		"BUILD_CONTROLLER_REGISTRY_CLIENT_ID:$(env_value BUILD_ADMIN_HYDRA_CLIENT_ID)" \
		"BUILD_CONTROLLER_REGISTRY_CLIENT_SECRET:$(env_value BUILD_ADMIN_HYDRA_CLIENT_SECRET)"; do
		key=${pair%%:*}
		value=${pair#*:}
		if [[ "$(env_value "$key")" != "$value" ]]; then
			set_env_var "$key" "$value"
			credentials_changed=true
		fi
	done
fi

# Database backups (ADR-0118): the Orchestrator declares the Barman Cloud plugin on a Cluster
# only when PLATFORM_DATABASE_BACKUP_OBJECT_STORE is set, and database-backup-credentials
# feeds the ObjectStore's Secret. It runs as database-admin's trusted ServiceAccount (the
# bucket is named after the verified service), so it reuses that client. The endpoint is the
# in-cluster SeaweedFS S3, which the Barman sidecar in each Cluster Pod reaches.
if [[ " ${exec_bootstrapped[*]} " == *" database "* ]]; then
	echo "==> wiring Database backups"
	for pair in \
		"DATABASE_BACKUP_CREDENTIALS_STORAGE_PLATFORM_ADMIN_ADDR:localhost:8001" \
		"DATABASE_BACKUP_CREDENTIALS_HYDRA_TOKEN_URL:$(env_value DATABASE_ADMIN_HYDRA_TOKEN_URL)" \
		"DATABASE_BACKUP_CREDENTIALS_HYDRA_CLIENT_ID:$(env_value DATABASE_ADMIN_HYDRA_CLIENT_ID)" \
		"DATABASE_BACKUP_CREDENTIALS_HYDRA_CLIENT_SECRET:$(env_value DATABASE_ADMIN_HYDRA_CLIENT_SECRET)"; do
		key=${pair%%:*}
		value=${pair#*:}
		if [[ "$(env_value "$key")" != "$value" ]]; then
			set_env_var "$key" "$value"
			credentials_changed=true
		fi
	done
	# :8081 (the default) is taken by other dev processes' probes.
	set_env_default DATABASE_BACKUP_CREDENTIALS_HEALTH_ADDR :8121
	set_env_default PLATFORM_DATABASE_BACKUP_OBJECT_STORE database-backups
	set_env_default PLATFORM_DATABASE_BACKUP_CREDENTIALS_SECRET database-backup-s3
	set_env_default PLATFORM_DATABASE_BACKUP_ENDPOINT_URL http://seaweedfs-s3.paas-storage.svc:8333
fi

# IAM Admin's WorkloadIdentityBinding RPCs (ADR-0063/0067) need Application
# Service (ownership check, through Traefik's internal entryPoint so ForwardAuth
# sets the trusted-service headers) and Project Service (cluster issuers), plus
# a confidential Hydra client allowed the jwt-bearer grant. Only wired when
# application-admin is up, since the RPCs call it.
if [[ " ${exec_bootstrapped[*]} " == *" application "* ]]; then
	echo "==> wiring IAM Admin's WorkloadIdentityBinding RPCs"
	wi_client_id=workload-identity-exchanger
	hydra_admin_url=$(env_value IAM_ADMIN_HYDRA_ADMIN_URL)
	hydra_public_url=$(env_value IAM_ADMIN_HYDRA_PUBLIC_URL)
	wi_secret=$(env_value IAM_ADMIN_WORKLOAD_IDENTITY_CLIENT_SECRET)
	wi_secret_is_new=false
	[[ -z $wi_secret ]] && wi_secret=$(openssl rand -hex 24) && wi_secret_is_new=true
	# Also recreate the client when Hydra lost it (reset DB) while .env kept the secret;
	# otherwise every exchange fails with a 401 from Hydra.
	if [[ $wi_secret_is_new == true ]] || ! curl -fsS "$hydra_admin_url/admin/clients/$wi_client_id" >/dev/null 2>&1; then
		# A secret is only shown once, so replace any client left by an earlier run.
		curl -fsS -X DELETE "$hydra_admin_url/admin/clients/$wi_client_id" >/dev/null 2>&1 || true
		curl -fsS -X POST "$hydra_admin_url/admin/clients" -H 'Content-Type: application/json' -d "{
			\"client_id\": \"$wi_client_id\",
			\"client_secret\": \"$wi_secret\",
			\"grant_types\": [\"urn:ietf:params:oauth:grant-type:jwt-bearer\"],
			\"scope\": \"workload_identity\",
			\"audience\": [\"minerva-gateway\"],
			\"token_endpoint_auth_method\": \"client_secret_basic\"
		}" >/dev/null
		if [[ $wi_secret_is_new == true ]]; then
			set_env_var IAM_ADMIN_WORKLOAD_IDENTITY_CLIENT_SECRET "$wi_secret"
			credentials_changed=true
		fi
	fi
	set_env_default IAM_ADMIN_WORKLOAD_IDENTITY_CLIENT_ID "$wi_client_id"
	# Pods' projected tokens must carry Hydra's token URL as aud (jwt-bearer grant);
	# iam-admin derives the same value from IAM_ADMIN_HYDRA_PUBLIC_URL.
	set_env_default PLATFORM_WORKLOAD_IDENTITY_AUDIENCE "${hydra_public_url%/}/oauth2/token"
	set_env_default IAM_ADMIN_WORKLOAD_IDENTITY_PROJECT_PLATFORM_ADDR localhost:8001
	set_env_default IAM_ADMIN_APPLICATION_PLATFORM_ADDR localhost:8001
fi

# Workloads get PLATFORM_GATEWAY_URL as MINERVA_API_URL, and inside a Pod "localhost" is the
# Pod itself. Environment NetworkPolicies also let Pods egress only to the cluster's Traefik
# (traefik namespace, :8000), never to the host where the dev gateway runs, so point it at that
# Traefik and bridge it to the host's gateway (deploy/dev/cluster/gateway-bridge.yaml). The
# bridge holds the WSL2 address, which changes whenever WSL restarts, so reapply it every run.
# Only a localhost or bare-IP URL is rewritten, so a hand-set hostname stays.
gateway_url=$(env_value PLATFORM_GATEWAY_URL)
if [[ $gateway_url =~ ^http://(localhost|[0-9.]+):([0-9]+)$ ]]; then
	want_gateway_url="http://traefik.traefik.svc:${BASH_REMATCH[2]}"
	echo "==> PLATFORM_GATEWAY_URL $gateway_url -> $want_gateway_url (Pods reach the gateway through the cluster's Traefik)"
	set_env_var PLATFORM_GATEWAY_URL "$want_gateway_url"
	credentials_changed=true
fi
if [[ $(env_value PLATFORM_GATEWAY_URL) == "http://traefik.traefik.svc:8000" ]]; then
	if ! "$(dirname "${BASH_SOURCE[0]}")/../deploy/dev/cluster/gateway-bridge.sh"; then
		echo "warning: deploy/dev/cluster/gateway-bridge.sh failed; workloads cannot reach the gateway until it succeeds (needs the dev cluster up)" >&2
	fi
fi

# function-admin's InvokeFunction (ADR-0113) trusts the apps wildcard certificate by
# pinning the cert itself in FUNCTION_ADMIN_INVOKE_CA_FILE. cert-manager's self-signed
# issuer makes a new one whenever the dev cluster is recreated (or the cert renews), which
# leaves the file stale and every invoke failing with "unknown authority". function-admin
# reads the file at startup, so a refreshed file needs the same `make dev` bounce.
invoke_ca_file=$(env_value FUNCTION_ADMIN_INVOKE_CA_FILE)
if [[ -n $invoke_ca_file ]]; then
	if apps_cert=$(kubectl -n traefik get secret apps-wildcard-tls -o jsonpath='{.data.tls\.crt}' 2>/dev/null | base64 -d) && [[ -n $apps_cert ]]; then
		if [[ "$(cat "$invoke_ca_file" 2>/dev/null)" == "$apps_cert" ]]; then
			echo "==> $invoke_ca_file matches the apps wildcard certificate"
		else
			echo "==> refreshing $invoke_ca_file from the apps-wildcard-tls secret"
			printf '%s\n' "$apps_cert" >"$invoke_ca_file"
			credentials_changed=true
		fi
	else
		echo "==> apps-wildcard-tls not readable via kubectl; skipping $invoke_ca_file sync (needs the dev cluster up)"
	fi
fi

if [[ $credentials_changed == true ]]; then
	echo "==> a service got a new Hydra credential or required setting in .env just now."
	echo "==> goreman only re-reads .env when \`make dev\` itself (re)starts - a per-service \`goreman run restart\` can never pick up a .env change, so this needs one full bounce of \`make dev\` instead."
	read -rp "==> In make dev's terminal: Ctrl+C, then \`make dev\` again. Press Enter here once its panes look stable... " _
else
	echo "==> no Hydra credentials changed this run; skipping the make dev restart"
fi

echo "==> confirming iam-admin is back up"
wait_for_op "iam-admin" service-accounts create --name=iam-admin

echo "==> pulling Project Service's permission catalog into IAM (ADR-0029)"
wait_for_op "iam-admin/project-admin" trusted-system-services init-catalog --service-name=project

echo "==> pulling Notification Service's permission catalog into IAM (ADR-0029)"
wait_for_op "iam-admin/notification-worker" trusted-system-services init-catalog --service-name=notification

echo "==> pulling IAM's own catalog and lifecycle into the registry (ADR-0075)"
wait_for_op "iam-admin" trusted-system-services init-catalog --service-name=iam

# ADR-0057: the internal Project (ADR-0025 Decision 1) never goes through
# CreateProject, so nothing has granted notification-worker's own trusted
# ServiceAccount the "iam.security.reviewer" RoleBinding on it - without
# this step, a PROJECT-scope notification event ever raised for the
# internal Project would fail to fan out forever. Idempotent
# (OnProjectServiceEnabled treats an already-granted RoleBinding as
# success), so safe to run every time this script runs, and worth re-running
# whenever a new CoreServiceEnabler is wired up in project_service.go.
op bootstrap enable-internal-project-core-services

# audit_admin_reachable: true if something is listening on audit-admin's
# internal platform port (AUDIT_ADMIN_PLATFORM_HTTP_ADDR, :8088 by default -
# ServiceOperatorService lives there, never on the public :8086 listener).
# `make dev FEATURES=audit`/`make dev-up FEATURES=audit` are opt-in (docs/guides/RUNBOOK.md's "Audit
# Log Service" section), so this step must not fail the whole script for
# everyone else when they aren't running.
audit_admin_reachable() {
	(exec 3<>/dev/tcp/127.0.0.1/8088) 2>/dev/null
}

optional_bootstrapped=""
if audit_admin_reachable; then
	echo "==> bootstrapping Audit Log Service's trusted ServiceAccount (ADR-0029/0050)"
	# No bootstrap_service_account/.env write here: unlike iam-admin/project-admin,
	# audit-admin holds no Hydra client credentials of its own (it never dials out
	# as a trusted system service - RUNBOOK.md "Registering the permission catalog
	# in IAM") and so needs no restart either.
	audit_out=$(op service-accounts create --name=audit-log-service)
	echo "$audit_out" >&2
	audit_sa_id=$(grep -oP '\(id \K[^)]+' <<<"$audit_out" | head -1)
	if [[ -z "$audit_sa_id" ]]; then
		echo "==> couldn't parse Audit Log Service's ServiceAccount id from: $audit_out" >&2
		exit 1
	fi
	# operator_endpoint's Host is how Traefik's internal entrypoint tells Audit
	# Log Service apart from Project/Notification (all three implement
	# ServiceOperatorService on the same paths) - must be
	# "audit-operator.localtest.me", not Project's or Notification's own
	# *-operator.localtest.me host: deploy/dev/traefik/local/service-operator-routers.yml.
	op trusted-system-services register \
		--service-account="$audit_sa_id" \
		--service-name=audit \
		--service-group=audit \
		--operator-endpoint=audit-operator.localtest.me:8001

	echo "==> pulling Audit Log Service's permission catalog into IAM (ADR-0029)"
	if ! wait_for_op "audit-admin" trusted-system-services init-catalog --service-name=audit; then
		exit 1
	fi
	optional_bootstrapped+=", audit-log-service"
else
	echo "==> skipping Audit Log Service (audit-admin's :8088 isn't reachable - run \`make dev-up FEATURES=audit\` then \`make dev FEATURES=audit\` first if you want it, then rerun this script)"
fi

if [[ $storage_bootstrapped == true ]]; then
	echo "==> pulling Storage Service's permission catalog into IAM (ADR-0029)"
	if ! wait_for_op "storage-admin" trusted-system-services init-catalog --service-name=storage; then
		exit 1
	fi
	optional_bootstrapped+=", storage-service"
else
	echo "==> skipped Storage Service (storage-admin's :8102 wasn't reachable - start it with \`goreman start \$(DEV_PROCS) storage-admin\` (needs KUBECONFIG) first if you want it, then rerun this script)"
fi

if [[ $registry_bootstrapped == true ]]; then
	echo "==> pulling Container Registry's permission catalog into IAM (ADR-0029)"
	if ! wait_for_op "registry-admin" trusted-system-services init-catalog --service-name=registry; then
		exit 1
	fi
	optional_bootstrapped+=", registry-service"
else
	echo "==> skipped Container Registry (registry-admin's :8104 wasn't reachable - start it with \`goreman start \$(DEV_PROCS) registry-admin\` first if you want it, then rerun this script)"
fi

for service in "${exec_bootstrapped[@]}"; do
	echo "==> pulling ${service^} Service's permission catalog into IAM (ADR-0029)"
	if ! wait_for_op "$service-admin" trusted-system-services init-catalog --service-name="$service"; then
		exit 1
	fi
	optional_bootstrapped+=", $service-service"
done

echo "==> done. project-service, iam-admin, and notification-service${optional_bootstrapped} are all bootstrapped."
