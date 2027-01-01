package function

import (
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/idfmt"
	"github.com/lon9/minerva/pkg/managedlabel"
	"github.com/lon9/minerva/pkg/resname"
	"github.com/lon9/minerva/pkg/workloadid"
	"github.com/lon9/minerva/pkg/workloadspec"
)

// Defaults and bounds mirror the CRD schema (apis/paas/v1beta1/function_types.go)
// so callers get a clean INVALID_ARGUMENT instead of an opaque API-server rejection.
const (
	maxDisplayNameRunes = 128

	defaultConcurrency    = 1
	maxConcurrency        = 100
	defaultTimeoutSeconds = 30
	maxTimeoutSeconds     = 300
	maxMinInstances       = 10
	defaultMaxInstances   = 10
	maxMaxInstances       = 100

	maxSchedules       = 10
	maxScheduleHeaders = 16
	maxSchedulePathLen = 1024
	maxScheduleBodyLen = 4096
	cronFieldCount     = 5

	maxEntryPointLength   = 128
	maxContainerWords     = 64
	maxContainerWordBytes = 4096
	// maxConfigRefLength is the DNS-1123 label ceiling; a ConfigRevision name is used as an object name.
	maxConfigRefLength = 63
)

var (
	// entryPointPattern admits Functions Framework function names, including
	// Java's fully qualified class names, and nothing a shell would interpret.
	entryPointPattern   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]*$`)
	scheduleNamePattern = regexp.MustCompile(`^[a-z]([-a-z0-9]{0,38}[a-z0-9])?$`)
	cronFieldPattern    = regexp.MustCompile(`^[0-9*/,A-Za-z?-]+$`)
	headerNamePattern   = regexp.MustCompile(`^[A-Za-z0-9-]+$`)
	scheduleMethods     = map[string]bool{"GET": true, "POST": true, "PUT": true, "PATCH": true, "DELETE": true}
)

// validateScope checks the identifiers every operation takes. They become a
// Namespace name and label values, so a malformed one is refused up front.
func validateScope(projectID, environmentID string) error {
	if projectID == "" {
		return invalidArgument("project_id must not be empty")
	}
	if !idfmt.IsEnvironmentID(environmentID) {
		return invalidArgument("environment_id is malformed")
	}
	return nil
}

func validateFunctionID(id string) error {
	if !workloadid.Valid(workloadid.Function, id) {
		return invalidArgument("function_id is malformed")
	}
	return nil
}

func validateVersionID(id string) error {
	if !workloadid.Valid(workloadid.FunctionVersion, id) {
		return invalidArgument("version_id is malformed")
	}
	return nil
}

func validateBuildID(id string) error {
	if !workloadid.Valid(workloadid.Build, id) {
		return invalidArgument("build_id is malformed")
	}
	return nil
}

// validateVersionInput checks what a FunctionVersion is made of: the entry
// point (a Functions Framework function name, empty for a custom image), the
// optional ConfigRevision name and the container overrides.
func validateVersionInput(entryPoint, configRef string, c paasv1beta1.FunctionContainerSpec) error {
	if entryPoint != "" && (len(entryPoint) > maxEntryPointLength || !entryPointPattern.MatchString(entryPoint)) {
		return invalidArgument("entry_point must be a function name of at most %d characters", maxEntryPointLength)
	}
	if configRef != "" && (len(configRef) > maxConfigRefLength || !idfmt.DNS1123Label.MatchString(configRef)) {
		return invalidArgument("config_ref must be a DNS-1123 label of at most %d characters", maxConfigRefLength)
	}
	return validateContainer(c)
}

func validateContainer(c paasv1beta1.FunctionContainerSpec) error {
	if len(c.Command) > maxContainerWords || len(c.Args) > maxContainerWords {
		return invalidArgument("container.command and container.args must have at most %d entries", maxContainerWords)
	}
	for _, word := range append(append([]string{}, c.Command...), c.Args...) {
		if len(word) > maxContainerWordBytes {
			return invalidArgument("container.command and container.args entries must be at most %d bytes", maxContainerWordBytes)
		}
	}
	if err := workloadspec.ValidateEnv(c.Env); err != nil {
		return invalidArgument("%v", err)
	}
	return nil
}

// validateName requires a DNS-1035 label of at most 40 characters (ADR-0080):
// every Function gets a default hostname derived from it.
func validateName(name string) error {
	if name == "" {
		return invalidArgument("name is required")
	}
	if err := resname.Validate(name); err != nil {
		return invalidArgument("%v", err)
	}
	return nil
}

// resolveSettings validates the settings and fills in the defaults a zero value
// stands for, so the stored Function always carries explicit values.
func resolveSettings(s Settings) (Settings, error) {
	if s.DisplayName == "" {
		return Settings{}, invalidArgument("display_name must not be empty")
	}
	if utf8.RuneCountInString(s.DisplayName) > maxDisplayNameRunes {
		return Settings{}, invalidArgument("display_name must be at most %d characters", maxDisplayNameRunes)
	}
	if s.Concurrency < 0 || s.Concurrency > maxConcurrency {
		return Settings{}, invalidArgument("concurrency must be between 1 and %d", maxConcurrency)
	}
	if s.TimeoutSeconds < 0 || s.TimeoutSeconds > maxTimeoutSeconds {
		return Settings{}, invalidArgument("timeout_seconds must be between 1 and %d", maxTimeoutSeconds)
	}
	if s.Scaling.MinInstances < 0 || s.Scaling.MinInstances > maxMinInstances {
		return Settings{}, invalidArgument("scaling.min_instances must be between 0 and %d", maxMinInstances)
	}
	if s.Scaling.MaxInstances < 0 || s.Scaling.MaxInstances > maxMaxInstances {
		return Settings{}, invalidArgument("scaling.max_instances must be between 1 and %d", maxMaxInstances)
	}
	out := s
	if out.Concurrency == 0 {
		out.Concurrency = defaultConcurrency
	}
	if out.TimeoutSeconds == 0 {
		out.TimeoutSeconds = defaultTimeoutSeconds
	}
	if out.Scaling.MaxInstances == 0 {
		out.Scaling.MaxInstances = defaultMaxInstances
	}
	if out.Scaling.MinInstances > out.Scaling.MaxInstances {
		return Settings{}, invalidArgument("scaling.min_instances must not exceed max_instances")
	}
	switch out.InvocationAuth {
	case "":
		out.InvocationAuth = paasv1beta1.FunctionAuthIAM
	case paasv1beta1.FunctionAuthIAM, paasv1beta1.FunctionAuthPublic:
	default:
		return Settings{}, invalidArgument("invocation_auth must be IAM or PUBLIC")
	}
	if err := validateSchedules(out.Schedules); err != nil {
		return Settings{}, err
	}
	triggers, err := resolveTriggers(out.Triggers)
	if err != nil {
		return Settings{}, err
	}
	out.Triggers = triggers
	return out, nil
}

func validateSchedules(schedules []paasv1beta1.FunctionSchedule) error {
	if len(schedules) > maxSchedules {
		return invalidArgument("schedules must have at most %d entries", maxSchedules)
	}
	seen := make(map[string]struct{}, len(schedules))
	for _, sc := range schedules {
		if _, dup := seen[sc.Name]; dup {
			return invalidArgument("schedule name %q is duplicated", sc.Name)
		}
		seen[sc.Name] = struct{}{}
		if err := validateSchedule(sc); err != nil {
			return err
		}
	}
	return nil
}

func validateSchedule(sc paasv1beta1.FunctionSchedule) error {
	if !scheduleNamePattern.MatchString(sc.Name) {
		return invalidArgument("schedule name %q must be a DNS-1035 label of at most 40 characters", sc.Name)
	}
	if err := validateCron(sc.Name, sc.Cron); err != nil {
		return err
	}
	if !scheduleMethods[sc.Method] {
		return invalidArgument("schedule %q method must be GET, POST, PUT, PATCH or DELETE", sc.Name)
	}
	if sc.Path == "" || len(sc.Path) > maxSchedulePathLen || !strings.HasPrefix(sc.Path, "/") {
		return invalidArgument("schedule %q path must start with \"/\" and be at most %d characters", sc.Name, maxSchedulePathLen)
	}
	if len(sc.Body) > maxScheduleBodyLen {
		return invalidArgument("schedule %q body must be at most %d bytes", sc.Name, maxScheduleBodyLen)
	}
	return validateScheduleHeaders(sc)
}

// validateCron requires exactly five fields: a CronJob schedule, evaluated in
// UTC, so the shortest interval is one minute.
func validateCron(name, cron string) error {
	fields := strings.Fields(cron)
	if len(fields) != cronFieldCount || strings.Join(fields, " ") != cron {
		return invalidArgument("schedule %q cron must have exactly %d space-separated fields", name, cronFieldCount)
	}
	for _, f := range fields {
		if !cronFieldPattern.MatchString(f) {
			return invalidArgument("schedule %q cron field %q has unsupported characters", name, f)
		}
	}
	return nil
}

// validateScheduleHeaders keeps the invoker's request well-formed: header names
// are tokens and values carry no line break that could smuggle another header.
func validateScheduleHeaders(sc paasv1beta1.FunctionSchedule) error {
	if len(sc.Headers) > maxScheduleHeaders {
		return invalidArgument("schedule %q headers must have at most %d entries", sc.Name, maxScheduleHeaders)
	}
	for name, value := range sc.Headers {
		if !headerNamePattern.MatchString(name) {
			return invalidArgument("schedule %q header name %q is not valid", sc.Name, name)
		}
		if strings.ContainsAny(value, "\r\n") {
			return invalidArgument("schedule %q header %q must not contain a line break", sc.Name, name)
		}
	}
	return nil
}

// updatablePaths are the top-level fields UpdateFunction can change. A mask may
// also list name at its current value (fieldmask.CheckImmutable has refused any
// change by then) so that a caller can send every field it owns; the rest is
// identity or status.
var updatablePaths = []string{"settings", "labels"}

// validateLabels refuses labels other than the reserved managed-by label.
func validateLabels(labels map[string]string) error {
	if err := managedlabel.Validate(labels); err != nil {
		return invalidArgument("%v", err)
	}
	return nil
}

// touches reports whether a resolved mask changes field or something under it.
func touches(paths []string, field string) bool {
	for _, p := range paths {
		if p == field || strings.HasPrefix(p, field+".") {
			return true
		}
	}
	return false
}

// requireUpdatable refuses a mask naming a field the caller cannot set.
func requireUpdatable(paths []string) error {
	for _, p := range paths {
		top, _, _ := strings.Cut(p, ".")
		if top != "name" && !slices.Contains(updatablePaths, top) {
			return invalidArgument("update_mask: %q cannot be updated (updatable: settings and the paths under it, labels)", p)
		}
	}
	return nil
}
