package main

import "github.com/lon9/minerva/pkg/platformevents"

// defaultNotificationSourceService is the service_name the Orchestrator is
// registered under as a trusted system service.
const defaultNotificationSourceService = "orchestrator"

// loadNotificationConfig reads how the Orchestrator publishes deploy
// notifications (design doc 8章). With no ORCHESTRATOR_NOTIFICATION_WORKER_ADDR
// publishing is off.
func loadNotificationConfig(getenv func(string) string) (platformevents.SenderConfig, error) {
	return platformevents.SenderConfigFromEnv(getenv, "ORCHESTRATOR", defaultNotificationSourceService)
}
