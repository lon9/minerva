package codehost

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
)

// maxChangeRequests bounds how many reviews are read in one look.
const maxChangeRequests = 10

// maxReviewComments is as many as GitHub gives at once.
const maxReviewComments = 100

const (
	changesRequested = "CHANGES_REQUESTED"
	stateApproved    = "APPROVED"
	stateOpen        = "OPEN"
	stateMerged      = "MERGED"
)

// Anybody may review in a public repository: only the reviews of people who may write are listed, and no texts.
const reviewsQuery = `query($owner: String!, $name: String!, $branch: String!) {
	repository(owner: $owner, name: $name) {
		pullRequests(headRefName: $branch, first: 50, orderBy: {field: CREATED_AT, direction: ASC}) {
			nodes {
				number state isCrossRepository headRefOid
				latestOpinionatedReviews(first: 100, writersOnly: true) { nodes { fullDatabaseId state author { __typename login } } }
			}
		}
	}
}`

const reviewsByQuery = `query($owner: String!, $name: String!, $number: Int!, $login: String!) {
	repository(owner: $owner, name: $name) {
		pullRequest(number: $number) {
			reviews(last: 50, author: $login, states: [CHANGES_REQUESTED, APPROVED]) { nodes { fullDatabaseId state submittedAt author { __typename login } } }
		}
	}
}`

type graphReviews struct {
	Nodes []graphReview `json:"nodes"`
}

type graphReview struct {
	ID        int64       `json:"fullDatabaseId,string"`
	State     string      `json:"state"`
	Submitted time.Time   `json:"submittedAt"`
	Author    *graphActor `json:"author"`
}

type graphPull struct {
	Number int           `json:"number"`
	State  string        `json:"state"`
	Fork   bool          `json:"isCrossRepository"`
	Head   string        `json:"headRefOid"`
	Latest *graphReviews `json:"latestOpinionatedReviews"`
}

// Reviews implements Host.
func (g *GitHub) Reviews(ctx context.Context, branch string, seen []int64) (Reviews, error) {
	pull, err := g.reviewedPull(ctx, branch)
	if err != nil {
		return Reviews{}, fmt.Errorf("look for the reviews of a pull request: %w", err)
	}
	reviews := Reviews{PullRequest: pull.Number, Head: pull.Head, Open: pull.State == stateOpen, Merged: pull.State == stateMerged}
	if !reviews.Open {
		return reviews, nil
	}
	for _, latest := range pull.Latest.Nodes {
		// Who approved since, or had the review dismissed, wants nothing any more.
		if latest.State != changesRequested || slices.Contains(seen, latest.ID) || !latest.Author.isPerson() {
			continue
		}
		may, err := g.isWriter(ctx, latest.Author.Login)
		if err != nil {
			return Reviews{}, err
		}
		if !may {
			continue
		}
		requests, err := g.requestsBy(ctx, pull.Number, latest.Author.Login, seen)
		if err != nil {
			return Reviews{}, fmt.Errorf("read the reviews of a pull request: %w", err)
		}
		reviews.Requests = append(reviews.Requests, requests...)
	}
	slices.SortFunc(reviews.Requests, func(a, b ChangeRequest) int { return a.submitted.Compare(b.submitted) })
	// The rest is read the next time.
	reviews.Requests = reviews.Requests[:min(len(reviews.Requests), maxChangeRequests)]
	for i, request := range reviews.Requests {
		if reviews.Requests[i].Text, err = g.reviewText(ctx, pull.Number, request.ID); err != nil {
			return Reviews{}, err
		}
	}
	return reviews, nil
}

// reviewedPull returns the pull request of the repository's own branch: the open one, or else the newest.
func (g *GitHub) reviewedPull(ctx context.Context, branch string) (graphPull, error) {
	var answer struct {
		PullRequests *struct {
			Nodes []*graphPull `json:"nodes"`
		} `json:"pullRequests"`
	}
	if err := g.graph(ctx, reviewsQuery, map[string]any{"branch": branch}, &answer); err != nil {
		return graphPull{}, err
	}
	if answer.PullRequests == nil {
		return graphPull{}, errors.New("GitHub's answer has no pull requests")
	}
	var found *graphPull
	for _, pull := range answer.PullRequests.Nodes {
		// A fork may have a branch of the same name.
		if pull == nil || pull.Fork || found != nil && found.State == stateOpen {
			continue
		}
		found = pull
	}
	if found == nil {
		return graphPull{}, errors.New("there is no pull request of the branch")
	}
	if found.Number <= 0 || found.Latest == nil {
		return graphPull{}, errors.New("GitHub's answer about a pull request is not complete")
	}
	return *found, nil
}

// requestsBy returns all that one person requested and has not approved since: a second review does not take the first back.
func (g *GitHub) requestsBy(ctx context.Context, number int, login string, seen []int64) ([]ChangeRequest, error) {
	var answer struct {
		PullRequest *struct {
			Reviews *graphReviews `json:"reviews"`
		} `json:"pullRequest"`
	}
	if err := g.graph(ctx, reviewsByQuery, map[string]any{"number": number, "login": login}, &answer); err != nil {
		return nil, err
	}
	if answer.PullRequest == nil || answer.PullRequest.Reviews == nil {
		return nil, errors.New("GitHub's answer has no reviews")
	}
	reviews := answer.PullRequest.Reviews.Nodes
	// GitHub might ignore a filter.
	reviews = slices.DeleteFunc(reviews, func(r graphReview) bool { return !r.Author.isPerson() || r.Author.Login != login })
	// Not the ids: a review has one from when it is begun.
	slices.SortStableFunc(reviews, func(a, b graphReview) int { return a.Submitted.Compare(b.Submitted) })
	var requests []ChangeRequest
	for _, review := range reviews {
		switch {
		case review.State == stateApproved:
			// That took back what was requested before.
			requests = nil
		case review.State == changesRequested && !slices.Contains(seen, review.ID):
			requests = append(requests, ChangeRequest{ID: review.ID, By: login, submitted: review.Submitted})
		}
	}
	return requests, nil
}

// reviewText is what a review says, with its comments on lines. Both are the reviewer's alone.
func (g *GitHub) reviewText(ctx context.Context, number int, id int64) (string, error) {
	path := fmt.Sprintf("/pulls/%d/reviews/%d", number, id)
	body, _, err := g.request(ctx, http.MethodGet, g.repositoryURL()+path, nil, http.StatusOK, maxResponseBytes)
	if err != nil {
		return "", fmt.Errorf("read a review: %w", err)
	}
	var review struct {
		Body string `json:"body"`
	}
	if err := json.Unmarshal(body, &review); err != nil {
		return "", errors.New("read a review: GitHub's answer cannot be read")
	}
	body, _, err = g.request(ctx, http.MethodGet, g.repositoryURL()+path+fmt.Sprintf("/comments?per_page=%d", maxReviewComments), nil, http.StatusOK, maxCommentsBytes)
	if err != nil {
		return "", fmt.Errorf("read the comments of a review: %w", err)
	}
	var comments []struct {
		Path         string `json:"path"`
		Body         string `json:"body"`
		Line         int    `json:"line"`
		OriginalLine int    `json:"original_line"`
		DiffHunk     string `json:"diff_hunk"`
	}
	if err := json.Unmarshal(body, &comments); err != nil {
		return "", errors.New("read the comments of a review: GitHub's answer cannot be read")
	}
	var parts []string
	if text := strings.TrimSpace(PlainText(review.Body)); text != "" {
		parts = append(parts, text)
	}
	for _, comment := range comments {
		// The model chose the name: it must not pass for something that the person wrote.
		place := "In " + firstRunes(strings.Join(strings.Fields(PlainText(comment.Path)), " "), maxPathRunes)
		if line := cmp.Or(comment.Line, comment.OriginalLine); line > 0 {
			place += fmt.Sprintf(", line %d", line)
			// The hunk ends with the line. The number may be of an older commit.
			lines := strings.Split(strings.TrimRight(PlainText(comment.DiffHunk), "\n"), "\n")
			if last := firstRunes(lines[len(lines)-1], maxPathRunes); last != "" {
				place += "\n> " + last
			}
		}
		parts = append(parts, place+"\n"+strings.TrimSpace(PlainText(comment.Body)))
	}
	if len(comments) >= maxReviewComments {
		parts = append(parts, fmt.Sprintf("(Only the first %d comments are read. Say so in the summary.)", maxReviewComments))
	}
	if len(parts) == 0 {
		return "(The review has no text.)", nil
	}
	return strings.Join(parts, "\n\n"), nil
}
