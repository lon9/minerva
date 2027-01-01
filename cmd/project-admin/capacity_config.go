package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"time"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/envconfig"
	"github.com/lon9/minerva/services/project"
)

// defaultCapacitySettings are provisional values (cluster-autoscaling-design.md
// 5.5): one spare, a week to prepare one, two months to procure machines, and,
// below a fifth of one cluster's default placement lines, a fixed notice (of
// what can still be placed) and a shortage of what the ACTIVE clusters can still
// take. The automatic activation of a spare on that shortage is off until the
// acceptance check has passed on a real cluster (ADR-0146).
var defaultCapacitySettings = project.CapacitySettings{
	StandbyTarget:         1,
	StandbyLeadDays:       7,
	HardwareLeadDays:      60,
	MarginDays:            7,
	MinRemainingUnits:     8000,
	MinRemainingFunctions: 480,
	AutoActivate:          false,
	ActivateBelow:         project.AutoActivationThresholds{Units: 8000, Functions: 480},
}

func loadCapacitySettings() (project.CapacitySettings, error) {
	settings := defaultCapacitySettings
	for key, field := range map[string]*int{
		"PROJECT_ADMIN_CAPACITY_STANDBY_TARGET":           &settings.StandbyTarget,
		"PROJECT_ADMIN_CAPACITY_STANDBY_LEAD_DAYS":        &settings.StandbyLeadDays,
		"PROJECT_ADMIN_CAPACITY_HARDWARE_LEAD_DAYS":       &settings.HardwareLeadDays,
		"PROJECT_ADMIN_CAPACITY_MARGIN_DAYS":              &settings.MarginDays,
		"PROJECT_ADMIN_CAPACITY_MIN_REMAINING_UNITS":      &settings.MinRemainingUnits,
		"PROJECT_ADMIN_CAPACITY_MIN_REMAINING_FUNCTIONS":  &settings.MinRemainingFunctions,
		"PROJECT_ADMIN_CAPACITY_ACTIVATE_BELOW_UNITS":     &settings.ActivateBelow.Units,
		"PROJECT_ADMIN_CAPACITY_ACTIVATE_BELOW_FUNCTIONS": &settings.ActivateBelow.Functions,
	} {
		value, err := envconfig.NonNegativeInt(key, *field)
		if err != nil {
			return project.CapacitySettings{}, err
		}
		*field = value
	}
	const autoActivateKey = "PROJECT_ADMIN_CAPACITY_AUTO_ACTIVATE"
	if raw := os.Getenv(autoActivateKey); raw != "" {
		enabled, err := strconv.ParseBool(raw)
		if err != nil {
			return project.CapacitySettings{}, fmt.Errorf("%s must be true or false, got %q", autoActivateKey, raw)
		}
		settings.AutoActivate = enabled
	}
	return settings, nil
}

// warnAboutActivationThresholds logs the clusters the automatic activation's
// thresholds are too high for. It only warns: the lines live in the database and
// can be changed while the process runs.
func warnAboutActivationThresholds(ctx context.Context, clusters *projectrepo.ClusterRepository, thresholds project.AutoActivationThresholds, logger *slog.Logger) {
	registered, err := clusters.List(ctx)
	if err != nil {
		logger.WarnContext(ctx, "project-admin: cannot check the activation thresholds against the clusters", "error", err)
		return
	}
	if small := project.ClustersTooSmallForThresholds(thresholds, registered); len(small) > 0 {
		logger.WarnContext(ctx, "project-admin: an activation threshold is above these clusters' placement lines, so activating one of them does not end a shortage and another spare follows",
			"cluster_ids", small, "below_units", thresholds.Units, "below_functions", thresholds.Functions)
	}
}

// clusterListRefreshInterval is how often the cluster list file is read again:
// a mounted ConfigMap reaches the Pod after the kubelet's own sync.
const clusterListRefreshInterval = 30 * time.Second
