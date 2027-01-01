package platformevents

import (
	"fmt"
	"strings"
)

// SenderConfigFromEnv reads how a controller publishes notifications from
// <prefix>_NOTIFICATION_WORKER_ADDR, <prefix>_PLATFORM_CA_FILE (a sender in a workload
// cluster), <prefix>_NOTIFICATION_SOURCE_SERVICE (default
// defaultSource) and <prefix>_HYDRA_TOKEN_URL / _CLIENT_ID / _CLIENT_SECRET. With no
// worker address publishing is off. The Hydra client is used only for that
// connection, so its variables are required exactly when the address is set.
func SenderConfigFromEnv(getenv func(string) string, prefix, defaultSource string) (SenderConfig, error) {
	sourceVar := prefix + "_NOTIFICATION_SOURCE_SERVICE"
	source := getenv(sourceVar)
	if source == "" {
		source = defaultSource
	}
	hydraVars := []string{prefix + "_HYDRA_TOKEN_URL", prefix + "_HYDRA_CLIENT_ID", prefix + "_HYDRA_CLIENT_SECRET"}
	cfg := SenderConfig{
		WorkerAddr:    getenv(prefix + "_NOTIFICATION_WORKER_ADDR"),
		SourceService: source,
		TokenURL:      getenv(hydraVars[0]),
		ClientID:      getenv(hydraVars[1]),
		ClientSecret:  getenv(hydraVars[2]),
		CAFile:        getenv(prefix + "_PLATFORM_CA_FILE"),
	}
	if cfg.WorkerAddr == "" {
		return cfg, nil
	}
	var missing []string
	for _, name := range hydraVars {
		if getenv(name) == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return SenderConfig{}, fmt.Errorf("%s_NOTIFICATION_WORKER_ADDR is set, so these env vars are required too: %s", prefix, strings.Join(missing, ", "))
	}
	if !ValidSourceService(cfg.SourceService) {
		return SenderConfig{}, fmt.Errorf("%s %q must be a lowercase service name of 1-63 characters: letters, digits and hyphens, not starting with a hyphen (the worker refuses any other name)", sourceVar, cfg.SourceService)
	}
	return cfg, nil
}
