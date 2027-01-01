#!/usr/bin/env bash
# Brings up docker-compose.yml's local dev infra (Postgres, Valkey, NATS, Hydra)
# and applies IAM's Postgres migrations. Run once before `goreman start`
# (see README.md's "Local development" section). Safe to re-run: compose
# reuses existing containers/volumes, and db.Migrate is idempotent.
#
# Pass --observability to also start otel-collector/Jaeger/Prometheus
# (docker-compose.yml's "observability" profile, off by default - see
# docs/design/observability-design.md).
#
# Pass --audit to also start ClickHouse (docker-compose.yml's "audit"
# profile, off by default - it's the heaviest local dependency) and apply
# Audit Log Service's Postgres + ClickHouse schema via `audit-admin migrate`
# (see docs/guides/RUNBOOK.md's "Audit Log Service" section). This needs the
# `audit` Postgres role/database, created by
# deploy/dev/compose/postgres-init/002-create-audit-database.sql on a fresh volume only
# - see that doc if you're reusing an older one.
#
# Pass --pubsub to also start the Tenant NATS (docker-compose.yml's "pubsub"
# profile) for PubSub Service: scripts/pubsub-dev-nats first writes its
# operator-mode conf, operator JWT and system .creds into tmp/nats-tenant/ and
# keeps the operator key in the dev cluster's Secret store, so KUBECONFIG must
# point at the cluster `make dev-cluster-up` creates.
#
# The flags can be combined.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."

compose_args=()
services=(postgres valkey nats hydra)
want_observability=false
want_audit=false
want_pubsub=false
for arg in "$@"; do
	case "$arg" in
	--observability)
		want_observability=true
		compose_args+=(--profile observability)
		services+=(otel-collector jaeger prometheus)
		;;
	--audit)
		want_audit=true
		compose_args+=(--profile audit)
		services+=(clickhouse)
		;;
	--pubsub)
		want_pubsub=true
		compose_args+=(--profile pubsub)
		services+=(nats-tenant)
		;;
	*)
		echo "usage: $0 [--observability] [--audit] [--pubsub]" >&2
		exit 1
		;;
	esac
done

if [[ "$want_pubsub" == true ]]; then
	# The Tenant NATS container mounts tmp/nats-tenant/, so generate it before
	# compose starts the service. The operator key goes into the dev cluster's
	# Secret store (pubsub-admin reads it from there), hence KUBECONFIG.
	echo "==> generating the Tenant NATS operator-mode files (needs KUBECONFIG of the dev cluster, see \`make dev-cluster-up\`)"
	go run ./scripts/pubsub-dev-nats
fi

if [[ "$want_observability" == true ]] && grep -qi microsoft /proc/version 2>/dev/null; then
	# Prometheus scrapes host processes through host.docker.internal; on WSL2 + Docker Desktop
	# the default host-gateway cannot reach them, so map the name to this distro's address.
	export MINERVA_HOST_IP="${MINERVA_HOST_IP:-$(hostname -I | awk '{print $1}')}"
	echo "==> WSL2 detected: Prometheus scrapes host processes at ${MINERVA_HOST_IP}"
fi

docker compose "${compose_args[@]}" up -d --wait "${services[@]}"

echo "==> applying IAM Postgres migrations"
go run ./scripts/migrate-db "postgres://iam:iam@localhost:5432/iam?sslmode=disable"

echo "==> applying Project Service Postgres migrations"
go run ./scripts/migrate-project-db "postgres://project:project@localhost:5432/project?sslmode=disable"

echo "==> applying Notification Service Postgres migrations"
NOTIFICATION_ADMIN_DATABASE_URL="postgres://notification:notification@localhost:5432/notification?sslmode=disable" \
	go run ./cmd/notification-admin migrate

if [[ "$want_audit" == true ]]; then
	echo "==> applying Audit Log Service Postgres + ClickHouse migrations"
	AUDIT_ADMIN_DATABASE_URL="postgres://audit:audit@localhost:5432/audit?sslmode=disable" \
		AUDIT_CLICKHOUSE_MIGRATE_DSN="clickhouse://audit_migrate:audit_migrate@localhost:9000" \
		go run ./cmd/audit-admin migrate
fi

# The Organization, AI, Routing, Metering and PubSub services migrate through `<service> migrate` (ADR-0143):
# the serving process never does. The database/role comes from deploy/dev/compose/postgres-init/
# on a fresh volume only, so a missing one is a hint, not a failure, for the optional services.
migrate_service() {
	local service=$1 db=$2 var=$3 required=$4
	if ! docker compose exec -T postgres psql -U "$db" -d "$db" -c 'select 1' >/dev/null 2>&1; then
		if [[ "$required" == true ]]; then
			echo "    the $db role/database is missing (this volume predates deploy/dev/compose/postgres-init/): create it once, see docs/guides/RUNBOOK.md" >&2
			exit 1
		fi
		echo "==> skipping $service migrations: the $db role/database does not exist on this volume"
		return 0
	fi
	echo "==> applying $service Postgres migrations"
	env "$var=postgres://$db:$db@localhost:5432/$db?sslmode=disable" go run "./cmd/$service" migrate
}

migrate_service organization-admin organization ORGANIZATION_ADMIN_DATABASE_URL false
migrate_service ai-admin ai AI_ADMIN_DATABASE_URL false
migrate_service secret-admin secret SECRET_ADMIN_DATABASE_URL false
migrate_service manifest-admin manifest MANIFEST_ADMIN_DATABASE_URL false
migrate_service routing-admin routing ROUTING_ADMIN_DATABASE_URL false
migrate_service metering-admin metering METERING_ADMIN_DATABASE_URL false
if [[ "$want_pubsub" == true ]]; then
	migrate_service pubsub-admin pubsub PUBSUB_ADMIN_DATABASE_URL true
fi

echo "==> infra is up. Next: cp .env.example .env (fill in the login provider values), then \`goreman start\`."
if [[ "$want_observability" == true ]]; then
	echo "==> Jaeger UI: http://localhost:16686"
	echo "==> Prometheus UI: http://localhost:9090"
fi
if [[ "$want_audit" == true ]]; then
	echo "==> ClickHouse is up and migrated. Next: \`make dev FEATURES=audit\` instead of \`make dev\` to also start audit-writer/audit-admin."
fi
