package main

import (
	"bytes"
	"context"
	"fmt"
	"path"
	"time"
	"unicode/utf8"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/agent"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/gitrepo"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/workplace"
)

// madeAgain are the files of the commit that the repository's generator makes again byte for byte, out
// of the rest of the commit: in a new workspace the files are put back as the base has them, the command
// runs, and each is compared. Neither its exit code nor what the workspace says of the files decides,
// only what they hold. A file that is not made again is judged like any other.
func (d *draft) madeAgain(ctx context.Context, name string, result gitrepo.Result, commit gitrepo.Commit) ([]string, error) {
	limited := ctx
	if deadline, ok := ctx.Deadline(); ok {
		var cancel context.CancelFunc
		// The review and the pull request still need their time.
		limited, cancel = context.WithTimeout(ctx, time.Until(deadline)/2)
		defer cancel()
	}
	same, err := d.compareGenerated(limited, name, result, commit)
	switch {
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case limited.Err() != nil:
		d.log.Warn("the generated files were not made again in time", "workspace", name)
		return nil, nil
	case err != nil:
		// This is asked for on top of the work, so it never stops it: a quota that has no room for one
		// more workspace would have everything done again and again. An outage shows in what follows.
		d.log.Warn("the generated files cannot be made again", "workspace", name, "error", d.p.cfg.Redact(err.Error()))
		return nil, nil
	}
	return same, nil
}

func (d *draft) compareGenerated(ctx context.Context, name string, result gitrepo.Result, commit gitrepo.Commit) ([]string, error) {
	generated := d.policy.Generated
	if generated == nil {
		return nil, nil
	}
	var candidates []string
	for _, change := range commit.Changes {
		// A name that is not UTF-8 would not be stored and compared as it is.
		if change.Kind != gitrepo.Deleted && generated.Matches(change.Path) && utf8.ValidString(change.Path) {
			candidates = append(candidates, change.Path)
		}
	}
	if len(candidates) == 0 {
		return nil, nil
	}
	without, candidates, err := d.p.store.Without(ctx, result, d.base, commit.ID, candidates)
	if err != nil || len(candidates) == 0 {
		return nil, err
	}

	opened, release, err := d.p.openWorkplace(ctx, d.workplaces, d.journal, name)
	if err != nil {
		return nil, fmt.Errorf("a workspace for the generated files: %w", err)
	}
	defer d.closeLater(opened, release, name)
	if err := d.p.store.HandOver(ctx, opened.TaskID, result, d.base, without); err != nil {
		return nil, err
	}
	bundle := path.Join(workplace.ResultDir, gitrepo.HandOverName)
	commands := append(cloneCommands(d.base), gitrepo.CheckoutCommand(workingDir, bundle, without))
	if err := d.p.exec(ctx, opened.WorkspaceID, commands...); err != nil {
		return nil, err
	}

	workspace := d.p.workspaces(opened.WorkspaceID)
	ended, err := agent.RunInRepository(ctx, workspace, repoDir, generated.Run, generated.Timeout)
	switch {
	case err != nil:
		return nil, fmt.Errorf("make the generated files: %w", err)
	case ended.TimedOut || ended.ExitCode == nil:
		d.log.Warn("the generator did not end", "workspace", name)
		return nil, nil
	}

	snapshot := d.p.store.Snapshot(result, d.base, commit.ID)
	var same []string
	for _, candidate := range candidates {
		want, err := snapshot.File(ctx, candidate)
		if err != nil {
			return nil, err
		}
		got, err := workspace.ReadFile(ctx, path.Join(repoDir, candidate))
		switch {
		case ctx.Err() != nil:
			return nil, ctx.Err()
		// A file that cannot be read, such as one over the platform's limit, is not the same.
		case err == nil && bytes.Equal(got, want):
			same = append(same, candidate)
		}
	}
	d.log.Info("generated files", "workspace", name, "exit_code", *ended.ExitCode, "changed", len(candidates), "made_again", len(same))
	return same, nil
}
