package application

import (
	"regexp"
	"slices"
	"strings"

	"github.com/robfig/cron/v3"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/idfmt"
	"github.com/lon9/minerva/pkg/resname"
	"github.com/lon9/minerva/pkg/workloadid"
	"github.com/lon9/minerva/pkg/workloadspec"
)

const (
	// maxConfigRefLength is the DNS-1123 label ceiling; a ConfigRevision name is used as an object name.
	maxConfigRefLength = 63

	// maxCommandEntries and maxCommandEntryBytes bound command and args: they are
	// copied into the CronJob, every batch Job and every Pod, so an unbounded list
	// could push those objects past what etcd accepts. They match the Job CRD.
	maxCommandEntries    = 64
	maxCommandEntryBytes = 4096

	defaultStartingDeadlineSeconds int32 = 60
	defaultActiveDeadlineSeconds   int32 = 3600
	maxActiveDeadlineSeconds       int32 = 21600
	maxBackoffLimit                int32 = 6
)

// scheduleShape is the Job CRD's schedule pattern: five single-space-separated
// fields, which rules out descriptors (@hourly) and TZ= prefixes that
// the cron parser would otherwise accept.
var scheduleShape = regexp.MustCompile(`^[0-9*/,A-Za-z?-]+( [0-9*/,A-Za-z?-]+){4}$`)

// cronParser accepts exactly the five standard fields, so the shortest
// interval is one minute (ADR-0085).
var cronParser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)

// jobUpdatablePaths are the top-level fields UpdateJob can change: the settings. name is listed
// too, but only at its current value (fieldmask.CheckImmutable has refused any change by then),
// so a caller can send every field it owns; the rest is identity or status.
var jobUpdatablePaths = []string{"name", "settings", "labels"}

// requireJobUpdatable refuses a mask naming a field the caller cannot set.
func requireJobUpdatable(paths []string) error {
	for _, p := range paths {
		top, _, _ := strings.Cut(p, ".")
		if !slices.Contains(jobUpdatablePaths, top) {
			return invalidArgument("update_mask: %q cannot be updated (updatable: name at its current value, settings.*, labels)", p)
		}
	}
	return nil
}

func validateJobID(id string) error {
	if !workloadid.Valid(workloadid.Job, id) {
		return invalidArgument("job_id is malformed")
	}
	return nil
}

// normalizeJobSpec fills the documented defaults and checks the result, so the
// caller gets a clean INVALID_ARGUMENT instead of an opaque API-server
// rejection and the stored spec is always complete.
func normalizeJobSpec(spec *paasv1beta1.JobSpec) error {
	if err := resname.Validate(spec.Name); err != nil {
		return invalidArgument("name: %v", err)
	}
	if err := validateDisplayName(spec.DisplayName); err != nil {
		return err
	}
	if !workloadid.Valid(workloadid.Build, spec.BuildRef) {
		return invalidArgument("build_id is malformed")
	}
	if spec.ConfigRef != "" && (len(spec.ConfigRef) > maxConfigRefLength || !idfmt.DNS1123Label.MatchString(spec.ConfigRef)) {
		return invalidArgument("config_ref is malformed")
	}
	if err := workloadspec.ValidateEnv(spec.Container.Env); err != nil {
		return invalidArgument("%s", err)
	}
	if err := validateCommandList("container.command", spec.Container.Command); err != nil {
		return err
	}
	if err := validateCommandList("container.args", spec.Container.Args); err != nil {
		return err
	}
	if err := validateResources(spec.Resources); err != nil {
		return err
	}
	if err := validateSchedule(spec.Schedule); err != nil {
		return err
	}
	if err := applyJobLimits(spec); err != nil {
		return err
	}
	return validateJobVolumes(spec)
}

func validateSchedule(schedule string) error {
	if schedule == "" {
		return nil
	}
	if !scheduleShape.MatchString(schedule) {
		return invalidArgument("schedule must be a five-field cron expression separated by single spaces")
	}
	if _, err := cronParser.Parse(schedule); err != nil {
		return invalidArgument("schedule is not a valid cron expression: %v", err)
	}
	return nil
}

// applyJobLimits defaults the unset limits and rejects values outside the caps
// ADR-0085 sets. Zero means unset for the deadlines; a backoff limit of zero is
// meaningful (no retries) and is also the default.
func applyJobLimits(spec *paasv1beta1.JobSpec) error {
	switch spec.ConcurrencyPolicy {
	case "":
		spec.ConcurrencyPolicy = paasv1beta1.JobConcurrencyForbid
	case paasv1beta1.JobConcurrencyForbid, paasv1beta1.JobConcurrencyAllow:
	default:
		return invalidArgument("concurrency_policy must be Forbid or Allow")
	}
	if spec.StartingDeadlineSeconds < 0 {
		return invalidArgument("starting_deadline_seconds must not be negative")
	}
	if spec.StartingDeadlineSeconds == 0 {
		spec.StartingDeadlineSeconds = defaultStartingDeadlineSeconds
	}
	if spec.ActiveDeadlineSeconds < 0 || spec.ActiveDeadlineSeconds > maxActiveDeadlineSeconds {
		return invalidArgument("active_deadline_seconds must be between 1 and %d", maxActiveDeadlineSeconds)
	}
	if spec.ActiveDeadlineSeconds == 0 {
		spec.ActiveDeadlineSeconds = defaultActiveDeadlineSeconds
	}
	if spec.BackoffLimit < 0 || spec.BackoffLimit > maxBackoffLimit {
		return invalidArgument("backoff_limit must be between 0 and %d", maxBackoffLimit)
	}
	return nil
}

func validateCommandList(field string, entries []string) error {
	if len(entries) > maxCommandEntries {
		return invalidArgument("%s must have at most %d entries", field, maxCommandEntries)
	}
	for _, e := range entries {
		if len(e) > maxCommandEntryBytes {
			return invalidArgument("%s entries must be at most %d bytes", field, maxCommandEntryBytes)
		}
	}
	return nil
}

// validateJobVolumes checks a Job's mounts and refuses ALLOW concurrency with one: two runs at
// once would both want the one holder a ReadWriteOnce Volume has (ADR-0176). Scheduled runs never
// overlap otherwise, because the CronJob is Forbid.
func validateJobVolumes(spec *paasv1beta1.JobSpec) error {
	if err := validateVolumeMounts(spec.Volumes); err != nil {
		return err
	}
	if len(spec.Volumes) > 0 && spec.ConcurrencyPolicy == paasv1beta1.JobConcurrencyAllow {
		return invalidArgument("concurrency_policy: a Job with a volume cannot use ALLOW; its runs must not overlap")
	}
	return nil
}
