package codehost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"strings"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/fault"
)

const (
	graphNotFound    = "NOT_FOUND"
	graphRateLimited = "RATE_LIMITED"
)

// graphError is an error in an answer that GitHub's GraphQL API gives with the status 200.
type graphError struct {
	Type    string `json:"type"`
	Message string `json:"message"`
	// Path is the field that has no value because of it.
	Path []any `json:"path"`
}

func (e *graphError) Error() string {
	reason := firstRunes(e.Message, maxReasonBytes)
	if e.Type != "" {
		reason = e.Type + ": " + reason
	}
	return "GitHub answered " + reason
}

func (e *graphError) kind() fault.Kind {
	// GitHub names no type if it could not finish.
	if e.Type == "" || e.Type == graphRateLimited {
		return fault.Temporary
	}
	return fault.Permanent
}

// missing says whether the field does not exist.
func (e *graphError) missing(field string) bool {
	return e.Type == graphNotFound && len(e.Path) > 0 && e.Path[len(e.Path)-1] == field
}

// graph asks the GraphQL API about the repository, which the query finds with $owner and $name, and reads
// the repository into answer. An answer with any error counts as none: a field that could not be read looks
// like an empty one.
func (g *GitHub) graph(ctx context.Context, query string, variables map[string]any, answer any) error {
	owner, name, _ := strings.Cut(g.repository, "/")
	all := map[string]any{"owner": owner, "name": name}
	maps.Copy(all, variables)
	payload, err := json.Marshal(map[string]any{"query": query, "variables": all})
	if err != nil {
		return err
	}
	body, _, err := g.request(ctx, http.MethodPost, g.APIURL+"/graphql", payload, http.StatusOK, maxResponseBytes)
	if err != nil {
		return err
	}
	var reply struct {
		Data struct {
			Repository json.RawMessage `json:"repository"`
		} `json:"data"`
		Errors []*graphError `json:"errors"`
	}
	if err := json.Unmarshal(body, &reply); err != nil {
		return errors.New("GitHub's answer cannot be read")
	}
	if len(reply.Errors) > 0 {
		first := reply.Errors[0]
		if first == nil {
			first = &graphError{Message: "with an error that it does not name"}
		}
		return fault.Mark(first, first.kind())
	}
	if len(reply.Data.Repository) == 0 || string(reply.Data.Repository) == "null" {
		return errors.New("GitHub's answer has no repository")
	}
	if err := json.Unmarshal(reply.Data.Repository, answer); err != nil {
		return fmt.Errorf("GitHub's answer cannot be read: %w", err)
	}
	return nil
}

// graphPage is where a list goes on.
type graphPage struct {
	HasNextPage bool   `json:"hasNextPage"`
	EndCursor   string `json:"endCursor"`
}
