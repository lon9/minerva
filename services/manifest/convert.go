package manifest

import (
	manifestv1 "github.com/lon9/minerva/proto/paas/manifest/v1"
	secretv1 "github.com/lon9/minerva/proto/paas/secret/v1"
	engine "github.com/lon9/minerva/sdk/go/manifest"
)

var planActions = map[engine.Action]manifestv1.PlanAction{
	engine.ActionNone:    manifestv1.PlanAction_PLAN_ACTION_UNCHANGED,
	engine.ActionCreate:  manifestv1.PlanAction_PLAN_ACTION_CREATE,
	engine.ActionUpdate:  manifestv1.PlanAction_PLAN_ACTION_UPDATE,
	engine.ActionReplace: manifestv1.PlanAction_PLAN_ACTION_REPLACE,
}

var resourceStatuses = map[engine.Status]manifestv1.ApplyStatus{
	engine.StatusCreated:   manifestv1.ApplyStatus_APPLY_STATUS_CREATED,
	engine.StatusUpdated:   manifestv1.ApplyStatus_APPLY_STATUS_UPDATED,
	engine.StatusUnchanged: manifestv1.ApplyStatus_APPLY_STATUS_UNCHANGED,
	engine.StatusPending:   manifestv1.ApplyStatus_APPLY_STATUS_PENDING,
	engine.StatusFailed:    manifestv1.ApplyStatus_APPLY_STATUS_FAILED,
	engine.StatusSkipped:   manifestv1.ApplyStatus_APPLY_STATUS_SKIPPED,
}

func planEntries(p engine.Plan) []*manifestv1.PlanEntry {
	out := make([]*manifestv1.PlanEntry, 0, len(p.Entries))
	for _, e := range p.Entries {
		entry := &manifestv1.PlanEntry{
			Kind: string(e.Resolved.Kind), Name: e.Resolved.Metadata.Name, Environment: e.Resolved.Metadata.Environment,
			Action: planActions[e.Change.Action], ChangedPaths: e.Change.Paths, ImmutablePaths: e.Change.Immutable,
			Warnings: e.Warnings,
		}
		if e.Release != nil {
			entry.ReleaseFrom, entry.ReleaseTo = e.Release.From, e.Release.To
			// A new Release is a change of the Application, as in the CLI.
			if e.Change.Action == engine.ActionNone {
				entry.Action = manifestv1.PlanAction_PLAN_ACTION_UPDATE
			}
		}
		out = append(out, entry)
	}
	return out
}

func missingSecrets(p engine.Plan, missing []engine.MissingSecretVersion) []*manifestv1.MissingSecret {
	declared := map[string]string{}
	for _, e := range p.Entries {
		if s, ok := e.Resolved.Spec.(*secretv1.CreateSecretRequest); ok {
			declared[e.Resolved.Metadata.Name] = s.GetDescription()
		}
	}
	out := make([]*manifestv1.MissingSecret, 0, len(missing))
	for _, m := range missing {
		description, isDeclared := declared[m.Secret]
		out = append(out, &manifestv1.MissingSecret{
			Name: m.Secret, Version: m.Version, Exists: m.Exists, NextVersion: m.NextVersion,
			Declared: isDeclared, Description: description,
		})
	}
	return out
}
