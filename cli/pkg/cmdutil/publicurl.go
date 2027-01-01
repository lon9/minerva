package cmdutil

import (
	"os"
	"strconv"
)

// EnvAppsPort is the port Applications and Functions are reachable on when it
// is not the standard 443 (the local dev cluster serves them on 9443 through
// `apps-forward`).
const EnvAppsPort = "MINERVA_APPS_PORT"

const maxPort = 65535

// PublicURL is the https URL of a workload's public hostname, "" while the
// hostname is not recorded yet (or always, for a worker Application). An
// unset or invalid MINERVA_APPS_PORT means the standard port.
func PublicURL(hostname string) string {
	if hostname == "" {
		return ""
	}
	url := "https://" + hostname
	if port, err := strconv.Atoi(os.Getenv(EnvAppsPort)); err == nil && port > 0 && port <= maxPort {
		url += ":" + strconv.Itoa(port)
	}
	return url
}
