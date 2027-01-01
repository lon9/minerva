package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
)

// scopedSession refuses tool calls whose project_id (or, when known,
// environment_id) differs from the request's. The model chooses the arguments,
// and prompt injection through tool output could point it at another Project
// the caller can also read; the caller's token alone would allow that.
type scopedSession struct {
	ToolSession
	projectID, envID string

	// projectEnvs is the project's Environment IDs, fetched on the first call
	// that names an environment_id when envID is unknown (Chat). A lookup that
	// fails is not cached, so the next call retries.
	mu          sync.Mutex
	projectEnvs map[string]struct{}
}

// scopeToolSession wraps inner so every call is checked against projectID and,
// when non-empty, envID. Chat has no Environment in its request, so an
// environment_id is then checked against the project's own Environments (one
// project_list_environments call through inner); a failed lookup refuses the
// call.
func scopeToolSession(inner ToolSession, projectID, envID string) ToolSession {
	return &scopedSession{ToolSession: inner, projectID: projectID, envID: envID}
}

// maxEnvironmentPages bounds the lookup so a misbehaving tool cannot loop it.
const maxEnvironmentPages = 20

var errToolScope = errors.New("tool arguments refer to a resource outside this request's project")

func (s *scopedSession) Run(ctx context.Context, name string, args json.RawMessage) (string, error) {
	if len(args) > 0 {
		var m map[string]json.RawMessage
		if err := json.Unmarshal(args, &m); err != nil {
			return "", fmt.Errorf("arguments must be a JSON object: %w", err)
		}
		if err := s.check(m, "project_id", s.projectID); err != nil {
			return "", err
		}
		if err := s.checkEnvironment(ctx, m); err != nil {
			return "", err
		}
	}
	return s.ToolSession.Run(ctx, name, args)
}

func (s *scopedSession) checkEnvironment(ctx context.Context, m map[string]json.RawMessage) error {
	if s.envID != "" {
		return s.check(m, "environment_id", s.envID)
	}
	raw, ok := m["environment_id"]
	if !ok {
		return nil
	}
	var got string
	if err := json.Unmarshal(raw, &got); err != nil {
		return fmt.Errorf("%w: environment_id", errToolScope)
	}
	envs, err := s.environments(ctx)
	if err != nil {
		return fmt.Errorf("verify environment_id: %w", err)
	}
	if _, ok := envs[got]; !ok {
		return fmt.Errorf("%w: environment_id", errToolScope)
	}
	return nil
}

func (s *scopedSession) environments(ctx context.Context) (map[string]struct{}, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.projectEnvs != nil {
		return s.projectEnvs, nil
	}
	envs := make(map[string]struct{})
	token := ""
	for range maxEnvironmentPages {
		args, err := json.Marshal(map[string]string{"project_id": s.projectID, "page_token": token})
		if err != nil {
			return nil, err
		}
		out, err := s.ToolSession.Run(ctx, "project_list_environments", args)
		if err != nil {
			return nil, err
		}
		var resp struct {
			Environments []struct {
				EnvironmentID string `json:"environment_id"`
			} `json:"environments"`
			NextPageToken string `json:"next_page_token"`
		}
		if err := json.Unmarshal([]byte(out), &resp); err != nil {
			return nil, fmt.Errorf("parse environments: %w", err)
		}
		for _, e := range resp.Environments {
			envs[e.EnvironmentID] = struct{}{}
		}
		if resp.NextPageToken == "" {
			s.projectEnvs = envs
			return envs, nil
		}
		token = resp.NextPageToken
	}
	return nil, errors.New("project has too many environments to verify environment_id")
}

func (s *scopedSession) check(m map[string]json.RawMessage, key, want string) error {
	raw, ok := m[key]
	if !ok {
		return nil
	}
	var got string
	if err := json.Unmarshal(raw, &got); err != nil || got != want {
		return fmt.Errorf("%w: %s", errToolScope, key)
	}
	return nil
}
