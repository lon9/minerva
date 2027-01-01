package codehost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

const (
	noticeTitle = "agent-orchestrator: notices"
	noticeIntro = "agent-orchestrator tells here what a person has to know, such as that it has stopped. " +
		"Subscribe to this issue to be notified. It can be closed: the notices still come here."

	// noticePage is how many issues are searched for the application's own, which was opened just before, so that it
	// is among the first. It is also how many comments are asked for at once.
	noticePage = 30
	// clockSkew is by how much GitHub's clock may be behind the database's.
	clockSkew = 5 * time.Minute
)

// Notify implements Host. The thread is an issue, and a notice a comment on it.
func (g *GitHub) Notify(ctx context.Context, notice Notice) (int, error) {
	if notice.Thread != 0 {
		err := g.comment(ctx, notice.Thread, notice)
		if !isGone(err) {
			return notice.Thread, err
		}
	}
	thread := 0
	if notice.Thread == 0 {
		// An earlier try may have opened it. Not so if it was known and is gone: its mark was public, and
		// what has it now is somebody's copy.
		var err error
		if thread, err = g.findNoticeIssue(ctx, notice.ThreadID); err != nil {
			return 0, err
		}
	}
	if thread == 0 {
		var err error
		if thread, err = g.openNoticeIssue(ctx, notice.ThreadID); err != nil {
			return 0, err
		}
	}
	return thread, g.comment(ctx, thread, notice)
}

// findNoticeIssue returns 0 if there is no such issue.
func (g *GitHub) findNoticeIssue(ctx context.Context, id string) (int, error) {
	query := url.Values{"state": {"all"}, "sort": {"created"}, "direction": {"desc"}, "per_page": {fmt.Sprint(noticePage)}}
	found, _, err := g.marked(ctx, "/issues?"+query.Encode(), id, maxResponseBytes)
	if err != nil {
		return 0, fmt.Errorf("look for the issue for notices: %w", err)
	}
	if len(found) == 0 {
		return 0, nil
	}
	// The oldest: somebody may have copied the mark since.
	return found[len(found)-1].Number, nil
}

func (g *GitHub) openNoticeIssue(ctx context.Context, id string) (int, error) {
	payload, err := json.Marshal(map[string]string{"title": noticeTitle, "body": noticeIntro + "\n\n" + mark(id)})
	if err != nil {
		return 0, err
	}
	body, err := g.call(ctx, http.MethodPost, "/issues", payload, http.StatusCreated)
	if err != nil {
		return 0, fmt.Errorf("open the issue for notices: %w", err)
	}
	var created struct {
		Number int `json:"number"`
	}
	if err := json.Unmarshal(body, &created); err != nil || created.Number <= 0 {
		return 0, errors.New("GitHub did not return the issue's number")
	}
	return created.Number, nil
}

// comment adds the notice to the issue, unless an earlier try did.
func (g *GitHub) comment(ctx context.Context, issue int, notice Notice) error {
	_, err := g.write(ctx, issue, notice.ID, notice.Text, notice.Again, notice.Time)
	return err
}
