package main

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"go.opentelemetry.io/otel"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/lon9/minerva/pkg/svcauth"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/services/storage"
)

const orphanReportInterval = time.Hour

// startOrphanReport reports Buckets whose Project is gone. It needs the same
// Project Service link as the Task check, so without it the report is off.
func startOrphanReport(ctx context.Context, cfg config, kube client.Client, logger *slog.Logger) error {
	if cfg.ProjectPlatformAdminAddr == "" {
		logger.InfoContext(ctx, "storage-admin: orphan Bucket report is off (STORAGE_ADMIN_PROJECT_PLATFORM_ADMIN_ADDR is unset)")
		return nil
	}
	projects, err := svcauth.DialClient(ctx, cfg.ProjectPlatformAdminAddr, cfg.HydraTokenURL, cfg.HydraClientID, cfg.HydraClientSecret,
		svcauth.GatewayAudience, projectv1.NewProjectPlatformAdminServiceClient)
	if err != nil {
		return fmt.Errorf("dial project platform admin: %w", err)
	}
	reporter := storage.NewOrphanReporter(kube, storage.NewProjectMissingFinder(projects))
	return storage.RunOrphanReport(ctx, reporter, otel.Meter(storage.OTelMeterName), orphanReportInterval, logger)
}
