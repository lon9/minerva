// Package reviewtask puts together what a model that reviews a change is told. The Application and the
// evaluation of its reviews use it, so that what is measured is what runs.
package reviewtask

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/gitrepo"
)

// maxDiffShown is how much of the change the reviewer is given at once. It reads the rest file by file.
const maxDiffShown = 48 << 10

// Issue begins what a reviewer is told with what the change is to do.
func Issue(text string) string { return "# The issue\n\n" + text }

// whole says whether a difference is shown to the reviewer in full, as text.
func whole(diff string) bool {
	return len(diff) <= maxDiffShown && !strings.Contains(diff, "\nBinary files ")
}

// Task is the issue and the change, without the author's account of it. issue is what Issue began. seen says
// that the whole change is in it.
func Task(ctx context.Context, issue string, snapshot gitrepo.Snapshot, generated []string) (text string, seen bool, err error) {
	changes, err := snapshot.Changes(ctx)
	if err != nil {
		return "", false, err
	}
	var task strings.Builder
	task.WriteString(issue)
	task.WriteString("\n\n---\n\n# The change to review\n\nFiles, as data:\n")
	for _, change := range changes {
		kind := "changed"
		switch change.Kind {
		case gitrepo.Added:
			kind = "added"
		case gitrepo.Deleted:
			kind = "deleted"
		}
		if slices.Contains(generated, change.Path) {
			kind = "made again by the repository's generator, not shown:"
		}
		fmt.Fprintf(&task, "\n> %s %s", kind, strings.Join(strings.Fields(change.Path), " "))
	}
	var diff string
	if len(generated) == 0 {
		diff, err = snapshot.Diff(ctx, "")
	} else {
		diff, err = snapshot.DiffExcept(ctx, generated)
	}
	switch {
	case errors.Is(err, gitrepo.ErrTooLarge):
		task.WriteString("\n\nThe change is too large to be shown here. Read it file by file with read_diff.")
		return task.String(), false, nil
	case err != nil:
		return "", false, err
	}
	seen = whole(diff)
	if len(diff) > maxDiffShown {
		diff = strings.ToValidUTF8(diff[:maxDiffShown], "") +
			fmt.Sprintf("\n[cut: the change has %d bytes. Read what is missing file by file with read_diff.]", len(diff))
	}
	task.WriteString("\n\nThe difference:\n\n" + diff)
	return task.String(), seen, nil
}
