package function

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
)

// A --schedule is NAME|CRON|METHOD|PATH with an optional BODY, which may itself
// contain '|'. A --schedule-header is NAME|KEY|VALUE, split the same way.
const (
	scheduleMinFields = 4
	scheduleMaxFields = 5
	headerFields      = 3
)

// A --trigger is NAME|TOPIC|SUBSCRIPTION with an optional BATCH_SIZE and PATH.
const (
	triggerMinFields = 3
	triggerMaxFields = 5
)

// settingsFlags holds the FunctionSettings flags shared by `functions create`
// and `functions update`.
type settingsFlags struct {
	displayName               string
	concurrency, timeout      int32
	minInstances, maxInstance int32
	cpuRequest, memoryRequest string
	cpuLimit, memoryLimit     string
	invocationAuth            string
	schedules                 []string
	scheduleHeaders           []string
	triggers                  []string
}

var resourceFlagNames = []string{"cpu-request", "memory-request", "cpu-limit", "memory-limit"}

// settingFlagNames lists every flag that sets a FunctionSettings field.
var settingFlagNames = append([]string{
	"display-name", "concurrency", "timeout", "min-instances", "max-instances", "invocation-auth", "schedule", "schedule-header", "trigger",
}, resourceFlagNames...)

func (s *settingsFlags) register(cmd *cobra.Command) {
	cmd.Flags().StringVar(&s.displayName, "display-name", "", "Function display name (on create, defaults to --name)")
	cmd.Flags().Int32Var(&s.concurrency, "concurrency", 0, "requests one instance handles at a time, 1-100 (default 1)")
	cmd.Flags().Int32Var(&s.timeout, "timeout", 0, "per-request time limit in seconds, 1-300 (default 30)")
	cmd.Flags().Int32Var(&s.minInstances, "min-instances", 0, "instances kept running, at most 10 (0 scales to zero)")
	cmd.Flags().Int32Var(&s.maxInstance, "max-instances", 0, "instance ceiling, 1-100 (default 10)")
	cmd.Flags().StringVar(&s.cpuRequest, "cpu-request", "", "guaranteed CPU per instance, e.g. 250m")
	cmd.Flags().StringVar(&s.memoryRequest, "memory-request", "", "guaranteed memory per instance, e.g. 128Mi")
	cmd.Flags().StringVar(&s.cpuLimit, "cpu-limit", "", "CPU ceiling per instance, e.g. 500m")
	cmd.Flags().StringVar(&s.memoryLimit, "memory-limit", "", "memory ceiling per instance, e.g. 256Mi")
	cmd.Flags().StringVar(&s.invocationAuth, "invocation-auth", authIAM,
		"who may call the endpoint: iam (Bearer token holding function.functions.invoke) or public (no credentials)")
	cmd.Flags().StringArrayVar(&s.schedules, "schedule", nil,
		"cron-driven call as NAME|CRON|METHOD|PATH[|BODY], e.g. \"nightly|0 3 * * *|POST|/run\" (repeatable, UTC; replaces all schedules on update)")
	cmd.Flags().StringArrayVar(&s.scheduleHeaders, "schedule-header", nil,
		"request header of a --schedule as NAME|KEY|VALUE, e.g. \"nightly|Content-Type|application/json\" (repeatable; NAME must be a --schedule of the same command)")
	cmd.Flags().StringArrayVar(&s.triggers, "trigger", nil,
		"PubSub delivery as NAME|TOPIC|SUBSCRIPTION[|BATCH_SIZE[|PATH]], e.g. \"orders|orders|thumbs|10|/events\" (repeatable; the Subscription must exist; replaces all triggers on update)")
}

func anyChanged(cmd *cobra.Command, names ...string) bool {
	for _, n := range names {
		if cmd.Flags().Changed(n) {
			return true
		}
	}
	return false
}

// maskPaths lists the update_mask paths of the settings the user gave flags
// for. Lists (schedules, triggers) and resources are replaced as a whole.
func (s *settingsFlags) maskPaths(cmd *cobra.Command) []string {
	var paths []string
	add := func(path string, flags ...string) {
		if anyChanged(cmd, flags...) {
			paths = append(paths, path)
		}
	}
	add("settings.display_name", "display-name")
	add("settings.concurrency", "concurrency")
	add("settings.timeout_seconds", "timeout")
	add("settings.scaling.min_instances", "min-instances")
	add("settings.scaling.max_instances", "max-instances")
	add("settings.resources", resourceFlagNames...)
	add("settings.invocation_auth", "invocation-auth")
	add("settings.schedules", "schedule", "schedule-header")
	add("settings.triggers", "trigger")
	return paths
}

// apply overlays the flags the user gave onto settings (a fresh value on
// create, the current one on update), so that values the flags do not name
// (the other resource quantities, the other schedules' headers) are carried over.
func (s *settingsFlags) apply(cmd *cobra.Command, settings *functionv1.FunctionSettings) error {
	if cmd.Flags().Changed("display-name") {
		settings.DisplayName = s.displayName
	}
	if cmd.Flags().Changed("concurrency") {
		settings.Concurrency = s.concurrency
	}
	if cmd.Flags().Changed("timeout") {
		settings.TimeoutSeconds = s.timeout
	}
	if anyChanged(cmd, "min-instances", "max-instances") {
		if settings.Scaling == nil {
			settings.Scaling = &functionv1.FunctionScaling{}
		}
		if cmd.Flags().Changed("min-instances") {
			settings.Scaling.MinInstances = s.minInstances
		}
		if cmd.Flags().Changed("max-instances") {
			settings.Scaling.MaxInstances = s.maxInstance
		}
	}
	if anyChanged(cmd, resourceFlagNames...) {
		settings.Resources = s.resources(settings.Resources)
	}
	if cmd.Flags().Changed("invocation-auth") || settings.InvocationAuth == functionv1.FunctionAuth_FUNCTION_AUTH_UNSPECIFIED {
		auth, err := parseAuth(s.invocationAuth)
		if err != nil {
			return err
		}
		settings.InvocationAuth = auth
	}
	if cmd.Flags().Changed("schedule") || cmd.Flags().Changed("schedule-header") {
		schedules, err := parseSchedules(s.schedules, s.scheduleHeaders)
		if err != nil {
			return err
		}
		settings.Schedules = schedules
	}
	if cmd.Flags().Changed("trigger") {
		triggers, err := parseTriggers(s.triggers)
		if err != nil {
			return err
		}
		settings.Triggers = triggers
	}
	return nil
}

// resources overlays the given resource flags onto current without touching
// the quantities the user did not name.
func (s *settingsFlags) resources(current *applicationv1.ResourceRequirements) *applicationv1.ResourceRequirements {
	out := &applicationv1.ResourceRequirements{Requests: &applicationv1.ResourceQuantities{}, Limits: &applicationv1.ResourceQuantities{}}
	if current != nil {
		if current.Requests != nil {
			out.Requests = &applicationv1.ResourceQuantities{Cpu: current.Requests.Cpu, Memory: current.Requests.Memory}
		}
		if current.Limits != nil {
			out.Limits = &applicationv1.ResourceQuantities{Cpu: current.Limits.Cpu, Memory: current.Limits.Memory}
		}
	}
	if s.cpuRequest != "" {
		out.Requests.Cpu = s.cpuRequest
	}
	if s.memoryRequest != "" {
		out.Requests.Memory = s.memoryRequest
	}
	if s.cpuLimit != "" {
		out.Limits.Cpu = s.cpuLimit
	}
	if s.memoryLimit != "" {
		out.Limits.Memory = s.memoryLimit
	}
	return out
}

func parseAuth(s string) (functionv1.FunctionAuth, error) {
	switch strings.ToLower(s) {
	case authIAM:
		return functionv1.FunctionAuth_FUNCTION_AUTH_IAM, nil
	case authPublic:
		return functionv1.FunctionAuth_FUNCTION_AUTH_PUBLIC, nil
	}
	return 0, fmt.Errorf("unknown --invocation-auth %q: want %s or %s", s, authIAM, authPublic)
}

func parseSchedules(raw, rawHeaders []string) ([]*functionv1.FunctionSchedule, error) {
	out := make([]*functionv1.FunctionSchedule, 0, len(raw))
	byName := make(map[string]*functionv1.FunctionSchedule, len(raw))
	for _, r := range raw {
		parts := strings.SplitN(r, "|", scheduleMaxFields)
		if len(parts) < scheduleMinFields {
			return nil, fmt.Errorf("invalid --schedule %q: want NAME|CRON|METHOD|PATH[|BODY]", r)
		}
		schedule := &functionv1.FunctionSchedule{
			Name: parts[0], Cron: parts[1], Method: strings.ToUpper(parts[2]), Path: parts[3],
		}
		if len(parts) == scheduleMaxFields {
			schedule.Body = parts[4]
		}
		out = append(out, schedule)
		byName[schedule.Name] = schedule
	}
	for _, r := range rawHeaders {
		parts := strings.SplitN(r, "|", headerFields)
		if len(parts) != headerFields {
			return nil, fmt.Errorf("invalid --schedule-header %q: want NAME|KEY|VALUE", r)
		}
		schedule, ok := byName[parts[0]]
		if !ok {
			return nil, fmt.Errorf("invalid --schedule-header %q: no --schedule named %q in this command", r, parts[0])
		}
		if schedule.Headers == nil {
			schedule.Headers = map[string]string{}
		}
		schedule.Headers[parts[1]] = parts[2]
	}
	return out, nil
}

func parseTriggers(raw []string) ([]*functionv1.FunctionTrigger, error) {
	out := make([]*functionv1.FunctionTrigger, 0, len(raw))
	for _, r := range raw {
		parts := strings.Split(r, "|")
		if len(parts) < triggerMinFields || len(parts) > triggerMaxFields {
			return nil, fmt.Errorf("invalid --trigger %q: want NAME|TOPIC|SUBSCRIPTION[|BATCH_SIZE[|PATH]]", r)
		}
		trigger := &functionv1.FunctionTrigger{
			Name: parts[0], Type: functionv1.FunctionTriggerType_FUNCTION_TRIGGER_TYPE_PUBSUB,
			Topic: parts[1], Subscription: parts[2],
		}
		if len(parts) > 3 {
			batch, err := strconv.ParseInt(parts[3], 10, 32)
			if err != nil {
				return nil, fmt.Errorf("invalid --trigger %q: BATCH_SIZE must be a number", r)
			}
			trigger.BatchSize = int32(batch)
		}
		if len(parts) > 4 {
			trigger.Path = parts[4]
		}
		out = append(out, trigger)
	}
	return out, nil
}
