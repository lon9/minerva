package codehost

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

const (
	// maxSearchPages bounds the search for one of the application's own comments.
	maxSearchPages = 10
	// maxReplyPages bounds how many comments are looked at, 100 to a page, and maxReplies how many are read.
	maxReplyPages = 10
	maxReplies    = 10
	// maxCommentsBytes holds a page of the longest comments there can be. Anybody can write them.
	maxCommentsBytes = 32 << 20
	// strangerFor is how long it is remembered that an account may not write. Without that, many of them would use up
	// the requests that the token may make.
	strangerFor = 30 * time.Minute
	// markPrefix begins what tells the application's own texts from those of people. The account does not: the
	// token can be a person's.
	markPrefix = "<!-- agent-orchestrator:"
)

// The texts are left out: anybody can write long ones, and an answer is only read up to a limit.
const repliesQuery = `query($owner: String!, $name: String!, $number: Int!, $before: String) {
	repository(owner: $owner, name: $name) {
		issueOrPullRequest(number: $number) {
			... on Issue { comments(last: 100, before: $before) { ...page } }
			... on PullRequest { comments(last: 100, before: $before) { ...page } }
		}
	}
}
fragment page on IssueCommentConnection {
	pageInfo { hasPreviousPage startCursor }
	nodes { fullDatabaseId author { __typename login } }
}`

// graphComment is a comment without its text.
type graphComment struct {
	ID     int64       `json:"fullDatabaseId,string"`
	Author *graphActor `json:"author"`
}

// Comment implements Host.
func (g *GitHub) Comment(ctx context.Context, comment Comment) (int64, error) {
	parts := []string{comment.Lead}
	if comment.Quote != "" {
		parts = append(parts, codeBlock(PlainText(comment.Quote)))
	}
	if comment.Text != "" {
		parts = append(parts, comment.Text)
	}
	id, err := g.write(ctx, comment.Issue, comment.ID, strings.Join(parts, "\n\n"), comment.Again, comment.Time)
	// Not 404: that is also the answer while the token has no access.
	if refused := (*refusal)(nil); errors.As(err, &refused) && refused.status == http.StatusGone {
		return 0, fmt.Errorf("%w: %w", ErrIssueGone, err)
	}
	return id, err
}

// write adds a comment to the issue, unless an earlier try did, and returns its id. mark is the random one that it
// is found by, and since when it was tried first.
func (g *GitHub) write(ctx context.Context, issue int, markID, text string, again bool, since time.Time) (int64, error) {
	path := fmt.Sprintf("/issues/%d/comments", issue)
	if again {
		if id, err := g.findComment(ctx, path, markID, since); err != nil || id != 0 {
			return id, err
		}
	}
	payload, err := json.Marshal(map[string]string{"body": text + "\n\n" + mark(markID)})
	if err != nil {
		return 0, err
	}
	body, err := g.call(ctx, http.MethodPost, path, payload, http.StatusCreated)
	if err != nil {
		return 0, fmt.Errorf("write a comment: %w", err)
	}
	var created struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(body, &created); err != nil || created.ID <= 0 {
		return 0, errors.New("GitHub did not return the comment's id")
	}
	return created.ID, nil
}

// findComment returns 0 if there is no such comment.
func (g *GitHub) findComment(ctx context.Context, path, markID string, since time.Time) (int64, error) {
	query := url.Values{"since": {since.Add(-clockSkew).UTC().Format(time.RFC3339)}, "per_page": {fmt.Sprint(noticePage)}}
	for page := 1; page <= maxSearchPages; page++ {
		query.Set("page", fmt.Sprint(page))
		found, listed, err := g.marked(ctx, path+"?"+query.Encode(), markID, maxCommentsBytes)
		if err != nil {
			return 0, fmt.Errorf("look for a comment: %w", err)
		}
		for _, comment := range found {
			// The mark is public since the first try: somebody may have added it to an older comment.
			if !comment.CreatedAt.Before(since.Add(-clockSkew)) {
				return comment.ID, nil
			}
		}
		if listed < noticePage {
			break
		}
	}
	return 0, nil
}

// markedEntry is an issue, or a comment, which has no number.
type markedEntry struct {
	ID     int64  `json:"id"`
	Number int    `json:"number"`
	Body   string `json:"body"`
	// CreatedAt does not change when a text is edited.
	CreatedAt time.Time `json:"created_at"`
	// PullRequest is set because GitHub lists pull requests as issues.
	PullRequest json.RawMessage `json:"pull_request"`
}

// marked returns the listed issues or comments that hold the mark, in their order, and how many were listed. The
// answer is read up to a limit in bytes.
func (g *GitHub) marked(ctx context.Context, path, id string, limit int64) (found []markedEntry, listed int, err error) {
	body, _, err := g.request(ctx, http.MethodGet, g.repositoryURL()+path, nil, http.StatusOK, limit)
	if err != nil {
		return nil, 0, err
	}
	list := json.NewDecoder(bytes.NewReader(body))
	if start, err := list.Token(); err != nil || start != json.Delim('[') {
		return nil, 0, errors.New("GitHub's answer cannot be read")
	}
	for list.More() {
		var entry markedEntry
		if list.Decode(&entry) != nil {
			// The answer is cut off at the limit. What is looked for comes early.
			break
		}
		listed++
		if entry.PullRequest == nil && strings.Contains(entry.Body, mark(id)) {
			found = append(found, entry)
		}
	}
	return found, listed, nil
}

// mark is a part of a text that readers do not see.
func mark(id string) string { return markPrefix + id + " -->" }

// isGone says whether the issue was deleted or moved to another repository.
func isGone(err error) bool {
	var refused *refusal
	if !errors.As(err, &refused) {
		return false
	}
	switch refused.status {
	case http.StatusNotFound, http.StatusGone, http.StatusMovedPermanently:
		return true
	}
	return false
}

// Replies implements Host. Only what a person wrote who may write to the repository is fetched.
func (g *GitHub) Replies(ctx context.Context, issue int, after int64) ([]Reply, error) {
	comments, err := g.commentsAfter(ctx, issue, after)
	if err != nil {
		return nil, fmt.Errorf("look for replies on issue %d: %w", issue, err)
	}
	writers := map[string]bool{}
	var replies []Reply
	read := 0
	for _, comment := range comments {
		if !comment.Author.isPerson() {
			continue
		}
		login := comment.Author.Login
		may, known := writers[login]
		if !known {
			if may, err = g.isWriter(ctx, login); err != nil {
				return nil, err
			}
			writers[login] = may
		}
		if !may {
			continue
		}
		if read++; read > maxReplies {
			break
		}
		text, err := g.commentText(ctx, comment.ID)
		if err != nil {
			return nil, err
		}
		if text = strings.TrimSpace(PlainText(text)); text != "" && !strings.Contains(text, markPrefix) {
			replies = append(replies, Reply{ID: comment.ID, By: login, Text: text})
		}
	}
	return replies, nil
}

// isWriter is mayWrite that remembers for a while who may not. A round that is cut off by its time limit gets further
// the next time.
func (g *GitHub) isWriter(ctx context.Context, login string) (bool, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	maps.DeleteFunc(g.strangers, func(_ string, since time.Time) bool { return time.Since(since) >= strangerFor })
	if _, stranger := g.strangers[login]; stranger {
		return false, nil
	}
	may, err := g.mayWrite(ctx, login)
	if err == nil && !may {
		if g.strangers == nil {
			g.strangers = map[string]time.Time{}
		}
		g.strangers[login] = time.Now()
	}
	return may, err
}

// commentsAfter returns the comments with a higher id, oldest first. An issue that is gone has none.
func (g *GitHub) commentsAfter(ctx context.Context, issue int, after int64) ([]graphComment, error) {
	var comments []graphComment
	variables := map[string]any{"number": issue}
	for range maxReplyPages {
		var answer struct {
			Issue *struct {
				Comments *struct {
					PageInfo struct {
						HasPreviousPage bool   `json:"hasPreviousPage"`
						StartCursor     string `json:"startCursor"`
					} `json:"pageInfo"`
					Nodes []graphComment `json:"nodes"`
				} `json:"comments"`
			} `json:"issueOrPullRequest"`
		}
		err := g.graph(ctx, repliesQuery, variables, &answer)
		if failed := (*graphError)(nil); errors.As(err, &failed) && failed.missing("issueOrPullRequest") {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if answer.Issue == nil || answer.Issue.Comments == nil {
			return nil, errors.New("GitHub's answer has no comments")
		}
		page := answer.Issue.Comments
		if slices.ContainsFunc(page.Nodes, func(c graphComment) bool { return c.ID <= 0 }) {
			return nil, errors.New("GitHub's answer about a comment is not complete")
		}
		newer := slices.DeleteFunc(slices.Clone(page.Nodes), func(c graphComment) bool { return c.ID <= after })
		comments = append(newer, comments...)
		if len(newer) < len(page.Nodes) || !page.PageInfo.HasPreviousPage {
			return comments, nil
		}
		variables["before"] = page.PageInfo.StartCursor
	}
	slog.Warn("there are more comments after a question than are looked at", "issue", issue, "pages", maxReplyPages)
	return comments, nil
}

// commentText returns an empty text if the comment was deleted.
func (g *GitHub) commentText(ctx context.Context, id int64) (string, error) {
	body, err := g.call(ctx, http.MethodGet, fmt.Sprintf("/issues/comments/%d", id), nil, http.StatusOK)
	if isGone(err) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read a reply: %w", err)
	}
	var comment struct {
		Body string `json:"body"`
	}
	if err := json.Unmarshal(body, &comment); err != nil {
		return "", errors.New("read a reply: GitHub's answer cannot be read")
	}
	return comment.Body, nil
}
