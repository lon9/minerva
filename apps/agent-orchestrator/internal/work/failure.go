package work

// The codes that name why work failed or waits. They are stored, counted in the statistics and shown in the
// comment on an issue. Those of a split task are in triage.go.
const (
	FailureStepLimit    = "step_limit"
	FailureTokenLimit   = "token_limit"
	FailureTimeLimit    = "time_limit"
	FailureContextLimit = "context_limit"
	FailureDailyLimit   = "daily_limit"
	FailureChecksFailed = "checks_failed"
	FailureCheckNotRun  = "check_not_run"
	FailureRefused      = "refused"
	FailureNoChanges    = "no_changes"
	FailureBranchTaken  = "branch_taken"
	FailureCIFailed     = "ci_failed"
	FailureNoAnswer     = "no_answer"
	FailureOutage       = "outage"
	FailureCredential   = "credential"
	FailureStopped      = "stopped"
	FailureOther        = "other"
)
