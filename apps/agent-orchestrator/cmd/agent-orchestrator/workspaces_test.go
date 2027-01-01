package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/agent"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/llm"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
)

// commitToOrigin adds files to the repository the pipeline works on.
func commitToOrigin(t *testing.T, p *pipeline, files map[string]string) {
	t.Helper()
	origin := hostOf(p).remote.URL
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(origin, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	shell(t, origin, "git", "add", ".")
	shell(t, origin, "git", "commit", "--quiet", "-m", "settings")
}

// meets has the agents of all runs wait for each other, so that each has its workspace before any of them
// asks for one for the checks.
type meets struct {
	together *sync.WaitGroup
	engine   agent.Engine
}

func (m meets) Run(ctx context.Context, assignment string) (agent.Outcome, error) {
	m.together.Done()
	m.together.Wait()
	return m.engine.Run(ctx, assignment)
}

// atOnce runs two works with as many slots as two works need at least.
func atOnce(t *testing.T, settings string, change func(dir string)) (*pipeline, *fakePlatform, chan struct{}) {
	t.Helper()
	p, platform, _ := newPipeline(t, nil)
	commitToOrigin(t, p, map[string]string{".agent-orchestrator.yaml": settings, "src.txt": "before\n"})
	slots := make(chan struct{}, 3)
	platform.change = change
	// The checks take long enough that those of both runs would be open at once.
	platform.helperDelay = 200 * time.Millisecond
	together := &sync.WaitGroup{}
	together.Add(2)
	p.newEngine = func(job agent.Job) agent.Engine {
		return meets{together: together, engine: testEngine(&scripted{replies: []llm.Response{finishes}})(job)}
	}
	p.workspaces = func(id string) agent.Workspace {
		if platform.isAgent(id) {
			return &toolRecorder{}
		}
		return &shellWorkspace{disk: platform.disk(id)}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var both sync.WaitGroup
	for _, claim := range []work.Claim{claimed(), {RunID: "r2", TokensLeftToday: 1_000_000, Work: work.Work{ID: "run2", Issue: sentinelIssue, Attempts: 1}}} {
		both.Go(func() {
			if _, err := p.Run(ctx, claim, &fakeJournal{slots: slots}); err != nil {
				t.Errorf("work %s: %v", claim.Work.ID, err)
			}
		})
	}
	both.Wait()
	return p, platform, slots
}

func TestWorksThatRunAtOnceDoNotWaitForEachOtherForTheChecks(t *testing.T) {
	p, platform, slots := atOnce(t, "checks: [{name: t, run: 'true'}]\n", func(dir string) {
		if err := os.WriteFile(filepath.Join(dir, "fixed.txt"), []byte("fixed"), 0o644); err != nil {
			t.Error(err)
		}
	})

	if got := len(hostOf(p).opened); got != 2 {
		t.Errorf("pull requests = %d, want 2", got)
	}
	if platform.peak > 3 {
		t.Errorf("workspaces at once = %d, want at most 3", platform.peak)
	}
	if len(slots) != 0 {
		t.Errorf("slots still taken = %d", len(slots))
	}
}

func TestWorksThatRunAtOnceStillMakeTheGeneratedFilesAgain(t *testing.T) {
	p, platform, _ := atOnce(t, "checks: [{name: t, run: 'true'}]\n"+makesUpper, func(dir string) {
		if err := os.MkdirAll(filepath.Join(dir, "gen"), 0o755); err != nil {
			t.Error(err)
		}
		for name, content := range map[string]string{"src.txt": "after\n", "gen/out.txt": "AFTER\n"} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
				t.Error(err)
			}
		}
	})

	opened := hostOf(p).opened
	if len(opened) != 2 {
		t.Fatalf("pull requests = %d, want 2", len(opened))
	}
	for _, request := range opened {
		if strings.Join(request.Generated, " ") != "gen/out.txt" {
			t.Errorf("generated = %q", request.Generated)
		}
	}
	if platform.peak > 3 {
		t.Errorf("workspaces at once = %d, want at most 3", platform.peak)
	}
}

func TestARunThatIsCancelledWhileItWaitsForASlotEnds(t *testing.T) {
	p, platform, _ := newPipeline(t, &scripted{replies: []llm.Response{finishes}})
	slots := make(chan struct{}, 1)
	slots <- struct{}{}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	_, err := p.Run(ctx, claimed(), &fakeJournal{slots: slots})

	if !errors.Is(err, context.DeadlineExceeded) || len(platform.disks) != 0 || len(slots) != 1 {
		t.Errorf("err = %v, workspaces = %d, slots taken = %d", err, len(platform.disks), len(slots))
	}
}

func TestWaitingForASlotForTheChecksCountsAsTheTimeOfTheRun(t *testing.T) {
	p, _, _ := newPipeline(t, &scripted{replies: []llm.Response{finishes}})
	commitToOrigin(t, p, map[string]string{".agent-orchestrator.yaml": "checks: [{name: t, run: 'true'}]\n"})
	p.cfg.MaxDuration = 2 * time.Second
	slots := make(chan struct{}, 2)
	slots <- struct{}{}

	_, err := p.Run(context.Background(), claimed(), &fakeJournal{slots: slots})

	if !errors.Is(err, agent.ErrTimeLimit) || len(slots) != 1 {
		t.Errorf("err = %v, slots taken = %d", err, len(slots))
	}
}

func TestASlotIsFreeAgainAfterAWorkspaceThatFailed(t *testing.T) {
	for name, fail := range map[string]func(*fakePlatform){
		"it cannot be made":    func(f *fakePlatform) { f.openErr = errors.New("no room") },
		"it cannot be removed": func(f *fakePlatform) { f.deleteErr = errors.New("cannot delete") },
	} {
		t.Run(name, func(t *testing.T) {
			p, platform, _ := newPipeline(t, &scripted{replies: []llm.Response{finishes}})
			commitToOrigin(t, p, map[string]string{".agent-orchestrator.yaml": "checks: [{name: t, run: 'true'}]\n"})
			slots := make(chan struct{}, 2)
			fail(platform)

			_, _ = p.Run(context.Background(), claimed(), &fakeJournal{slots: slots})

			if len(slots) != 0 {
				t.Errorf("slots still taken = %d", len(slots))
			}
		})
	}
}
