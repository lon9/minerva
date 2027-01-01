// Package notificationrepo implements Postgres-backed repositories for
// Notification Service's own schema (db/notification/migrations):
// notification_events, notification_recipients, notification_reads.
// Mirrors db/projectrepo's shape: one repository type per table, sharing the
// same minimal querier interface (notification-service-design.md 5章).
package notificationrepo

import (
	"github.com/lon9/minerva/pkg/dbquery"
)

// querier is satisfied by *pgxpool.Pool and pgx.Tx, so repositories work
// standalone or inside a caller-managed transaction.
type querier = dbquery.Querier
