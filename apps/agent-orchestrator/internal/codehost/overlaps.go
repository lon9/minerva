package codehost

import (
	"context"
	"errors"
	"fmt"
)

// maxPullPages bounds how many open pull requests are looked at, 25 to a page.
const maxPullPages = 4

const openPullsQuery = `query($owner: String!, $name: String!, $after: String) {
	repository(owner: $owner, name: $name) {
		pullRequests(states: OPEN, first: 25, after: $after, orderBy: {field: UPDATED_AT, direction: DESC}) {
			pageInfo { hasNextPage endCursor }
			nodes { number headRefName isCrossRepository files(first: 100) { pageInfo { hasNextPage } nodes { path } } }
		}
	}
}`

// Overlaps implements Host.
func (g *GitHub) Overlaps(ctx context.Context, branch string, paths []string) (Overlaps, error) {
	ours := make(map[string]bool, len(paths))
	for _, path := range paths {
		ours[path] = true
	}
	found := Overlaps{}
	variables := map[string]any{}
	for range maxPullPages {
		var answer struct {
			PullRequests *struct {
				PageInfo graphPage `json:"pageInfo"`
				Nodes    []*struct {
					Number            int    `json:"number"`
					HeadRefName       string `json:"headRefName"`
					IsCrossRepository bool   `json:"isCrossRepository"`
					Files             *struct {
						PageInfo graphPage `json:"pageInfo"`
						Nodes    []struct {
							Path string `json:"path"`
						} `json:"nodes"`
					} `json:"files"`
				} `json:"nodes"`
			} `json:"pullRequests"`
		}
		err := g.graph(ctx, openPullsQuery, variables, &answer)
		if err == nil && answer.PullRequests == nil {
			err = errors.New("GitHub's answer has none")
		}
		if err != nil {
			found.Partial = true
			return found, fmt.Errorf("look at the open pull requests: %w", err)
		}
		for _, pull := range answer.PullRequests.Nodes {
			if pull == nil || pull.Files == nil {
				found.Partial = true
				continue
			}
			// A fork may have a branch of the same name.
			if pull.HeadRefName == branch && !pull.IsCrossRepository {
				continue
			}
			same := 0
			for _, file := range pull.Files.Nodes {
				if ours[file.Path] {
					same++
				}
			}
			switch {
			case same > 0:
				found.PullRequests = append(found.PullRequests, Overlap{Number: pull.Number, Files: same})
			case pull.Files.PageInfo.HasNextPage:
				found.Partial = true
			}
		}
		if !answer.PullRequests.PageInfo.HasNextPage {
			return found, nil
		}
		variables["after"] = answer.PullRequests.PageInfo.EndCursor
	}
	found.Partial = true
	return found, nil
}
