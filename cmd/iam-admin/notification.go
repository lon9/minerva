package main

import (
	"context"
	"log/slog"
	"strings"

	"github.com/lon9/minerva/pkg/platformevents"
)

// newNotificationRecorder connects IAM Admin to notification-worker
// (notification-service-design.md 3章, docs/todo/notification-service-implementation-todo.md
// Phase 7). With no NotificationWorkerAddr it returns a recorder that
// discards events, so a deployment without the Notification Service runs
// unchanged. The connection and its lifecycle are platformevents.Connect's;
// see it for how the returned shutdown function and ctx behave.
//
// The ingest token comes from IAM Admin's own Hydra client (the one
// newAuditRecorder already uses), so no new credential is stored. As there,
// the token URL is derived from HydraPublicURL.
func newNotificationRecorder(ctx context.Context, cfg config, logger *slog.Logger) (platformevents.Recorder, func(context.Context) error, error) {
	return platformevents.Connect(ctx, platformevents.SenderConfig{
		WorkerAddr:    cfg.NotificationWorkerAddr,
		SourceService: cfg.NotificationSourceService,
		TokenURL:      strings.TrimSuffix(cfg.HydraPublicURL, "/") + "/oauth2/token",
		ClientID:      cfg.HydraClientID,
		ClientSecret:  cfg.HydraClientSecret,
		Logger:        logger,
	})
}
