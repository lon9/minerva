package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/gitrepo"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/llm"
)

func TestSchedulesAreReadFromTheRepository(t *testing.T) {
	p, _, _ := newPipeline(t, nil)
	if got, err := p.Settings(context.Background()); err != nil || got.Schedules != nil {
		t.Errorf("without the file: %v, %v", got, err)
	}
	hostOf(p).file = []byte("schedules: [{name: tidy, at: 03:00, issue: x}]")
	if got, err := p.Settings(context.Background()); err != nil || len(got.Schedules) != 1 || got.Schedules[0].Name != "tidy" {
		t.Errorf("schedules = %v, %v", got, err)
	}
	hostOf(p).file = []byte("schedule: []")
	if _, err := p.Settings(context.Background()); err == nil {
		t.Error("a file with a mistake is taken for one without schedules")
	}
}

// Otherwise three quiet days would stop all new work.
func TestScheduledWorkMayFindNothingToChange(t *testing.T) {
	for _, schedule := range []string{"tidy", ""} {
		model := &scripted{replies: []llm.Response{finishes}}
		p, platform, _ := newPipeline(t, model)
		platform.change = func(string) {}
		claim := claimed()
		claim.Work.Schedule = schedule

		got, err := p.Run(context.Background(), claim, &fakeJournal{})

		if schedule == "" && !errors.Is(err, gitrepo.ErrNoChanges) || schedule != "" && (err != nil || got.PullRequestURL != "") {
			t.Errorf("schedule %q: %+v, %v", schedule, got, err)
		}
		if told := strings.Contains(p.assignment(claim, gitrepo.Base{}, "", nil), "nothing to change"); told != (schedule != "") {
			t.Errorf("schedule %q: told = %v", schedule, told)
		}
	}
}
