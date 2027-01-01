package join

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/lon9/minerva/cli-operator/internal/clusterconfig"
	"github.com/lon9/minerva/cli-operator/internal/clusters/clustervalues"
)

// Rule is one connection the network must allow. From and To are "platform",
// "storage", "nats" or "cluster:<id>": only the operator's environment knows the addresses behind
// them, where NAT may be in between.
type Rule struct {
	From     string `json:"from"`
	To       string `json:"to"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Protocol string `json:"protocol"`
}

// Admission is what a network admission hook reads on standard input.
type Admission struct {
	ClusterID string `json:"clusterId"`
	Rules     []Rule `json:"rules"`
}

// hookTimeout bounds the operator's hook (ADR-0147).
const hookTimeout = 10 * time.Minute

// admissionRules lists what must be open, given the address the Platform
// reaches the cluster's apiserver at, and the one the cluster reaches the
// Platform's at.
func (r *run) admissionRules(api, platformAPI hostPort) Admission {
	cluster := "cluster:" + r.cfg.ID
	out := func(to, host string, port int) Rule {
		return Rule{From: cluster, To: to, Host: host, Port: port, Protocol: "tcp"}
	}
	// The cluster's apiserver reads the Platform's keys to verify its tokens.
	rules := []Rule{out("platform", platformAPI.host, platformAPI.port)}
	for _, entrance := range clustervalues.PlatformEntrances(r.plan.Inventory.Platform.Dedicated()) {
		rules = append(rules, out(entrance.On, entrance.Host(r.plan.Inventory.Platform.Domain), entrance.Port))
	}
	rules = append(rules, Rule{From: "platform", To: cluster, Host: api.host, Port: api.port, Protocol: "tcp"})
	return Admission{ClusterID: r.cfg.ID, Rules: rules}
}

// network has the connections opened, in the operator's way. Nothing here can
// try them: the join and verify checks that use them do. One is tried for a
// k3s cluster, whose apiserver join has just told to trust the Platform: it can
// verify a token once it reads the Platform's keys.
func (r *run) network(ctx context.Context) (string, error) {
	detail, err := r.admit(ctx)
	if err != nil || r.cfg.Distribution != clusterconfig.DistributionK3s {
		return detail, err
	}
	err = r.retry(ctx, func(ctx context.Context) error {
		_, err := r.deps.Trust(ctx)
		return err
	})
	if err != nil {
		return "", fmt.Errorf("the cluster does not accept the Platform's tokens: can its apiserver reach %s, and does a "+
			"setting of k3s override %s? %w", r.cfg.Platform.APIServerURL, authFile, err)
	}
	return detail + "; the cluster accepts the Platform's tokens", nil
}

func (r *run) admit(ctx context.Context) (string, error) {
	api, err := apiServerAddress(r.cfg.APIServerURL)
	if err != nil {
		return "", err
	}
	// The operator's kubeconfig names the Platform's apiserver, unless the
	// config says where the cluster is to reach it.
	platformAPI := r.platformAPI
	if r.cfg.Distribution == clusterconfig.DistributionK3s {
		if platformAPI, err = apiServerAddress(r.cfg.Platform.APIServerURL); err != nil {
			return "", fmt.Errorf("platform.%w", err)
		}
	}
	admission := r.admissionRules(api, platformAPI)
	if r.cfg.NetworkAdmission.Mode == clusterconfig.AdmissionHook {
		return r.runHook(ctx, admission)
	}
	r.logf("allow these connections:")
	for _, rule := range admission.Rules {
		r.logf("  %s -> %s  %s %s:%d", rule.From, rule.To, rule.Protocol, rule.Host, rule.Port)
	}
	if r.opts.NetworkAdmitted {
		return "the operator says the network is open", nil
	}
	if r.deps.Confirm == nil {
		return "", errors.New("open the connections listed above, then run again with --network-admitted")
	}
	open, err := r.deps.Confirm(ctx)
	if err != nil {
		return "", fmt.Errorf("ask whether the network is open: %w", err)
	}
	if !open {
		return "", errors.New("not confirmed: open the connections listed above, then run again")
	}
	return "the operator says the network is open", nil
}

func (r *run) runHook(ctx context.Context, admission Admission) (string, error) {
	input, err := json.Marshal(admission)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, hookTimeout)
	defer cancel()
	hook := r.cfg.NetworkAdmission.Hook
	if err := r.deps.Run(ctx, Command{Name: hook, Stdin: bytes.NewReader(input)}); err != nil {
		return "", fmt.Errorf("the network admission hook %s failed: %w", hook, err)
	}
	return fmt.Sprintf("%s allowed %d connections", hook, len(admission.Rules)), nil
}
