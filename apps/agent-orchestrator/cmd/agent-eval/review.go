package main

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/agent"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/gitrepo"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/instructions"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/plantask"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/reviewtask"
)

// maxNestedInstructions is as many as the Application names to its models.
const maxNestedInstructions = 50

// reviewed says which commit of which repository is reviewed.
type reviewed struct{ repo, base, commit string }

// plan is the look for defects as the Application would have it made, at the first area under path. work
// is an empty directory of this run.
func (r reviewed) plan(ctx context.Context, work, path string, refactoring bool, limits agent.Limits) (agent.Job, string, error) {
	r.commit = r.base
	job, _, err := r.job(ctx, work, "", limits)
	if err != nil {
		return agent.Job{}, "", err
	}
	entries, err := job.Reader.(gitrepo.Snapshot).Entries(ctx)
	if err != nil {
		return agent.Job{}, "", err
	}
	var files []plantask.File
	for _, entry := range entries {
		files = append(files, plantask.File(entry))
	}
	var paths []string
	if path != "" {
		paths = []string{path}
	}
	areas := plantask.Areas(files, paths, plantask.MaxFiles)
	if len(areas) == 0 {
		return agent.Job{}, "", errors.New("there is no file under -path")
	}
	job.Plan, job.Refactoring = true, refactoring
	return job, plantask.Text(areas[0], nil, refactoring), nil
}

// job is the review as the Application would have it made: with the same reading tools, the same account of
// the change and the instructions of the base commit. work is an empty directory of this run.
func (r reviewed) job(ctx context.Context, work, issue string, limits agent.Limits) (agent.Job, string, error) {
	store, err := gitrepo.New(work, work)
	if err != nil {
		return agent.Job{}, "", err
	}
	dir, err := filepath.Abs(filepath.Join(r.repo, ".git"))
	if err != nil {
		return agent.Job{}, "", err
	}
	result, base := gitrepo.Result{Dir: dir}, gitrepo.Base{Commit: r.base}
	before := store.Snapshot(result, base, r.base)
	files, err := before.Files(ctx, "")
	if err != nil {
		return agent.Job{}, "", err
	}
	var nested []string
	for _, name := range files {
		for _, known := range instructions.FileNames {
			if filepath.Base(name) == known && len(nested) < maxNestedInstructions {
				nested = append(nested, name)
			}
		}
	}
	guidance, err := instructions.Load(func(name string, _ int) ([]byte, error) { return before.File(ctx, name) }, r.base, nil, nested)
	if err != nil {
		return agent.Job{}, "", err
	}
	snapshot := store.Snapshot(result, base, r.commit)
	task, _, err := reviewtask.Task(ctx, reviewtask.Issue(issue), snapshot, nil)
	if err != nil {
		return agent.Job{}, "", err
	}
	return agent.Job{Reader: snapshot, Instructions: guidance.Text, Limits: limits}, task, nil
}
