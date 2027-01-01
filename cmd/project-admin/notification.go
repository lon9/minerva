package main

import (
	"context"
	"log/slog"

	"github.com/lon9/minerva/pkg/platformevents"
)

// newNotificationRecorder connects Project Service to notification-worker
// (notification-service-design.md 3章, docs/todo/notification-service-implementation-todo.md
// Phase 7). With no NotificationWorkerAddr it returns a recorder that
// discards events, so a deployment without the Notification Service runs
// unchanged. The connection and its lifecycle are platformevents.Connect's;
// see it for how the returned shutdown function and ctx behave.
func newNotificationRecorder(ctx context.Context, cfg config, logger *slog.Logger) (platformevents.Recorder, func(context.Context) error, error) {
	return platformevents.Connect(ctx, platformevents.SenderConfig{
		WorkerAddr:    cfg.NotificationWorkerAddr,
		SourceService: cfg.NotificationSourceService,
		TokenURL:      cfg.HydraTokenURL,
		ClientID:      cfg.HydraClientID,
		ClientSecret:  cfg.HydraClientSecret,
		Logger:        logger,
	})
}
