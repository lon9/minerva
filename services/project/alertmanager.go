package project

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// watchdogAlert is the always-firing heartbeat the Prometheus chart sends so a
// silent Alertmanager is noticed; it is not a problem to show an Operator.
const watchdogAlert = "Watchdog"

// maxAlertmanagerBody bounds what is read from Alertmanager.
const maxAlertmanagerBody = 4 << 20

// FiringAlert is one alert Alertmanager reports as active.
type FiringAlert struct {
	Name     string
	Severity string
	Summary  string
	StartsAt time.Time
}

// alertSource reads the alerts firing now: *AlertmanagerClient.
type alertSource interface {
	Firing(ctx context.Context) ([]FiringAlert, error)
}

// AlertmanagerClient reads Alertmanager's v2 API.
type AlertmanagerClient struct {
	baseURL string
	http    *http.Client
}

// NewAlertmanagerClient returns a client for the Alertmanager at baseURL.
func NewAlertmanagerClient(baseURL string, client *http.Client) *AlertmanagerClient {
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}
	return &AlertmanagerClient{baseURL: strings.TrimRight(baseURL, "/"), http: client}
}

type alertmanagerAlert struct {
	Labels      map[string]string `json:"labels"`
	Annotations map[string]string `json:"annotations"`
	StartsAt    time.Time         `json:"startsAt"`
}

// Firing returns the active alerts that are neither silenced nor inhibited,
// without the Watchdog heartbeat.
func (c *AlertmanagerClient) Firing(ctx context.Context) ([]FiringAlert, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		c.baseURL+"/api/v2/alerts?active=true&inhibited=false&silenced=false", nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("alertmanager returned %s", resp.Status)
	}
	var raw []alertmanagerAlert
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxAlertmanagerBody)).Decode(&raw); err != nil {
		return nil, fmt.Errorf("decode alertmanager response: %w", err)
	}
	alerts := make([]FiringAlert, 0, len(raw))
	for _, a := range raw {
		if a.Labels["alertname"] == watchdogAlert {
			continue
		}
		alerts = append(alerts, FiringAlert{
			Name: a.Labels["alertname"], Severity: a.Labels["severity"],
			Summary: a.Annotations["summary"], StartsAt: a.StartsAt,
		})
	}
	return alerts, nil
}
