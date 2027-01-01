package codehost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// maxIssuePages bounds how many issues with the label are looked at, 50 to a page.
const maxIssuePages = 10

// issueFields are what decides whether an issue may be worked on. closedByPullRequestsReferences are the
// open pull requests that are linked to it, by a keyword or by hand.
const issueFields = `number
	assignees(first: 1) { totalCount }
	timelineItems(last: 50, itemTypes: LABELED_EVENT) {
		nodes { ... on LabeledEvent { id createdAt actor { __typename login } label { name } } }
	}
	closedByPullRequestsReferences(first: 1) { totalCount }`

// The texts are left out: with them a page could be longer than what is read of an answer.
const markedIssuesQuery = `query($owner: String!, $name: String!, $label: String!, $after: String) {
	repository(owner: $owner, name: $name) {
		issues(labels: [$label], states: OPEN, first: 50, after: $after, orderBy: {field: CREATED_AT, direction: ASC}) {
			pageInfo { hasNextPage endCursor }
			nodes { ` + issueFields + ` }
		}
	}
}`

const markedIssueQuery = `query($owner: String!, $name: String!, $number: Int!) {
	repository(owner: $owner, name: $name) {
		issue(number: $number) {
			title body state lastEditedAt
			editor { __typename login }
			renames: timelineItems(last: 1, itemTypes: RENAMED_TITLE_EVENT) {
				nodes { ... on RenamedTitleEvent { createdAt actor { __typename login } } }
			}
			labels(first: 100) { nodes { name } }
			` + issueFields + `
		}
	}
}`

type graphCount struct {
	TotalCount int `json:"totalCount"`
}

type graphIssue struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	Body   string `json:"body"`
	State  string `json:"state"`
	Labels struct {
		Nodes []struct {
			Name string `json:"name"`
		} `json:"nodes"`
	} `json:"labels"`
	// LastEditedAt is zero if the body was never edited, and Editor who did it last.
	LastEditedAt time.Time   `json:"lastEditedAt"`
	Editor       *graphActor `json:"editor"`
	Renames      *struct {
		Nodes []struct {
			CreatedAt time.Time   `json:"createdAt"`
			Actor     *graphActor `json:"actor"`
		} `json:"nodes"`
	} `json:"renames"`
	Assignees     *graphCount `json:"assignees"`
	PullRequests  *graphCount `json:"closedByPullRequestsReferences"`
	TimelineItems *struct {
		Nodes []labeling `json:"nodes"`
	} `json:"timelineItems"`
}

// graphActor is an account. It is nil if the account was deleted.
type graphActor struct {
	Type  string `json:"__typename"`
	Login string `json:"login"`
}

func (a *graphActor) isPerson() bool { return a != nil && a.Type == "User" && a.Login != "" }

// labeling is that somebody put a label on an issue.
type labeling struct {
	ID        string      `json:"id"`
	CreatedAt time.Time   `json:"createdAt"`
	Actor     *graphActor `json:"actor"`
	Label     struct {
		Name string `json:"name"`
	} `json:"label"`
}

// lastLabeling returns the last time that the label was put on the issue, or nil. Whoever put it there before, it
// was taken off since.
func (i *graphIssue) lastLabeling(label string) *labeling {
	for n := len(i.TimelineItems.Nodes) - 1; n >= 0; n-- {
		if event := &i.TimelineItems.Nodes[n]; strings.EqualFold(event.Label.Name, label) {
			return event
		}
	}
	return nil
}

// mark returns the issue as marked with the label, or ErrIssueNotReady. It does not look at what the person
// may do.
func (i *graphIssue) mark(label string) (Issue, error) {
	if i.Number <= 0 || i.Assignees == nil || i.PullRequests == nil || i.TimelineItems == nil {
		return Issue{}, errors.New("GitHub's answer about an issue is not complete")
	}
	switch {
	case i.Assignees.TotalCount > 0:
		return Issue{}, notReady("somebody is assigned to it")
	case i.PullRequests.TotalCount > 0:
		return Issue{}, notReady("an open pull request is linked to it")
	}
	event := i.lastLabeling(label)
	switch {
	case event == nil:
		return Issue{}, notReady("it is not known who put the label on it")
	case event.ID == "" || !event.Actor.isPerson():
		return Issue{}, notReady("no person put the label on it")
	}
	return Issue{Number: i.Number, Mark: event.ID, MarkedBy: event.Actor.Login, Title: i.Title, Body: i.Body}, nil
}

// changedSince returns who changed the title or the body last, if that was after the time. A nil in it is an
// account that was deleted.
func (i *graphIssue) changedSince(marked time.Time) (by []*graphActor) {
	if !i.LastEditedAt.Before(marked) {
		by = append(by, i.Editor)
	}
	for _, rename := range i.Renames.Nodes {
		if !rename.CreatedAt.Before(marked) {
			by = append(by, rename.Actor)
		}
	}
	return by
}

func notReady(why string) error { return fmt.Errorf("%w: %s", ErrIssueNotReady, why) }

// MarkedIssues implements Host.
func (g *GitHub) MarkedIssues(ctx context.Context, label string) ([]Issue, error) {
	var ready []Issue
	// Few people put the label on many issues.
	allowed := map[string]bool{}
	variables := map[string]any{"label": label}
	for range maxIssuePages {
		var answer struct {
			Issues *struct {
				PageInfo graphPage     `json:"pageInfo"`
				Nodes    []*graphIssue `json:"nodes"`
			} `json:"issues"`
		}
		if err := g.graph(ctx, markedIssuesQuery, variables, &answer); err != nil {
			return nil, fmt.Errorf("look for marked issues: %w", err)
		}
		if answer.Issues == nil {
			return nil, errors.New("look for marked issues: GitHub's answer has no issues")
		}
		for _, node := range answer.Issues.Nodes {
			if node == nil {
				continue
			}
			issue, err := node.mark(label)
			if errors.Is(err, ErrIssueNotReady) {
				continue
			}
			if err != nil {
				return nil, fmt.Errorf("look for marked issues: %w", err)
			}
			may, known := allowed[issue.MarkedBy]
			if !known {
				if may, err = g.mayWrite(ctx, issue.MarkedBy); err != nil {
					return nil, err
				}
				allowed[issue.MarkedBy] = may
			}
			if may {
				ready = append(ready, issue)
			}
		}
		if !answer.Issues.PageInfo.HasNextPage {
			return ready, nil
		}
		variables["after"] = answer.Issues.PageInfo.EndCursor
	}
	slog.Warn("there are more marked issues than are looked at: take the label off the old ones", "pages", maxIssuePages)
	return ready, nil
}

// MarkedIssue implements Host.
func (g *GitHub) MarkedIssue(ctx context.Context, label string, number int) (Issue, error) {
	var answer struct {
		Issue *graphIssue `json:"issue"`
	}
	err := g.graph(ctx, markedIssueQuery, map[string]any{"number": number}, &answer)
	if failed := (*graphError)(nil); errors.As(err, &failed) && failed.missing("issue") {
		return Issue{}, notReady("it does not exist any more")
	}
	if err != nil {
		return Issue{}, fmt.Errorf("read issue %d: %w", number, err)
	}
	if answer.Issue == nil {
		return Issue{}, fmt.Errorf("read issue %d: GitHub's answer has no issue", number)
	}
	if answer.Issue.State != "OPEN" {
		return Issue{}, notReady("it is closed")
	}
	labeled := false
	for _, l := range answer.Issue.Labels.Nodes {
		labeled = labeled || strings.EqualFold(l.Name, label)
	}
	if !labeled {
		return Issue{}, notReady("the label was taken off")
	}
	issue, err := answer.Issue.mark(label)
	if err != nil {
		return Issue{}, fmt.Errorf("issue %d: %w", number, err)
	}
	may, err := g.mayWrite(ctx, issue.MarkedBy)
	if err != nil {
		return Issue{}, err
	}
	if !may {
		return Issue{}, notReady("who put the label on it may not write to the repository")
	}
	marked := answer.Issue.lastLabeling(label).CreatedAt
	if marked.IsZero() || answer.Issue.Renames == nil {
		return Issue{}, fmt.Errorf("read issue %d: GitHub's answer is not complete", number)
	}
	for _, by := range answer.Issue.changedSince(marked) {
		may := false
		if by.isPerson() {
			if may, err = g.mayWrite(ctx, by.Login); err != nil {
				return Issue{}, err
			}
		}
		issue.Rewritten = issue.Rewritten || !may
	}
	return issue, nil
}

// mayWrite says whether the account may write to the repository. GitHub has "write" stand for the role
// Maintain too, and "read" for Triage.
func (g *GitHub) mayWrite(ctx context.Context, login string) (bool, error) {
	body, err := g.call(ctx, http.MethodGet, "/collaborators/"+url.PathEscape(login)+"/permission", nil, http.StatusOK)
	if refused := (*refusal)(nil); errors.As(err, &refused) && refused.status == http.StatusNotFound {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("look up what a person may do: %w", err)
	}
	var answer struct {
		Permission string `json:"permission"`
	}
	if err := json.Unmarshal(body, &answer); err != nil || answer.Permission == "" {
		return false, errors.New("look up what a person may do: GitHub's answer cannot be read")
	}
	return answer.Permission == "admin" || answer.Permission == "write", nil
}
