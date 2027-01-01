package ai

import (
	"context"
	"encoding/json"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/llm"
)

type recordingSession struct{ called []json.RawMessage }

func (s *recordingSession) Tools() []llm.ToolDefinition { return nil }
func (s *recordingSession) Close() error                { return nil }
func (s *recordingSession) Run(_ context.Context, _ string, args json.RawMessage) (string, error) {
	s.called = append(s.called, args)
	return "ok", nil
}

func TestScopeToolSession(t *testing.T) {
	const project, env = "11111111-1111-1111-1111-111111111111", "22222222-2222-2222-2222-222222222222"
	const other = "99999999-9999-9999-9999-999999999999"
	tests := []struct {
		name    string
		env     string
		args    string
		allowed bool
	}{
		{"own project", env, `{"project_id":"` + project + `"}`, true},
		{"foreign project", env, `{"project_id":"` + other + `"}`, false},
		{"no project argument", env, `{}`, true},
		{"empty arguments", env, ``, true},
		{"non-string project", env, `{"project_id":123}`, false},
		{"foreign environment when env is known", env, `{"project_id":"` + project + `","environment_id":"` + other + `"}`, false},
		{"own environment", env, `{"project_id":"` + project + `","environment_id":"` + env + `"}`, true},
		{"non-object arguments", env, `[1]`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			inner := &recordingSession{}
			s := scopeToolSession(inner, project, tt.env)

			// Act
			_, err := s.Run(context.Background(), "t", json.RawMessage(tt.args))

			// Assert
			if tt.allowed {
				require.NoError(t, err)
				require.Len(t, inner.called, 1)
				return
			}
			require.Error(t, err)
			require.Empty(t, inner.called, "a refused call must not reach the tool")
		})
	}
}

// envLister answers project_list_environments like the real adapter tool does
// (protojson with proto field names) and records every call.
type envLister struct {
	recordingSession
	envs    []string
	pages   int // when >0, envs are served this many per page
	listErr error
	lists   int
}

func (s *envLister) Run(ctx context.Context, name string, args json.RawMessage) (string, error) {
	if name != "project_list_environments" {
		return s.recordingSession.Run(ctx, name, args)
	}
	s.lists++
	if s.listErr != nil {
		return "", s.listErr
	}
	var in struct {
		PageToken string `json:"page_token"`
	}
	_ = json.Unmarshal(args, &in)
	from, to, next := 0, len(s.envs), ""
	if s.pages > 0 {
		if in.PageToken != "" {
			from, _ = strconv.Atoi(in.PageToken)
		}
		to = min(from+s.pages, len(s.envs))
		if to < len(s.envs) {
			next = strconv.Itoa(to)
		}
	}
	items := make([]map[string]string, 0, to-from)
	for _, id := range s.envs[from:to] {
		items = append(items, map[string]string{"environment_id": id})
	}
	out, _ := json.Marshal(map[string]any{"environments": items, "next_page_token": next})
	return string(out), nil
}

func TestScopeToolSession_VerifiesEnvironmentMembershipWhenEnvIsUnknown(t *testing.T) {
	const project = "11111111-1111-1111-1111-111111111111"
	const mine = "22222222-2222-2222-2222-222222222222"
	const foreign = "99999999-9999-9999-9999-999999999999"
	run := func(inner *envLister, args string) error {
		_, err := scopeToolSession(inner, project, "").Run(context.Background(), "t", json.RawMessage(args))
		return err
	}

	t.Run("an environment of the project passes", func(t *testing.T) {
		inner := &envLister{envs: []string{mine}}
		require.NoError(t, run(inner, `{"project_id":"`+project+`","environment_id":"`+mine+`"}`))
		require.Len(t, inner.called, 1)
	})
	t.Run("an environment of another project is refused", func(t *testing.T) {
		inner := &envLister{envs: []string{mine}}
		require.ErrorIs(t, run(inner, `{"project_id":"`+project+`","environment_id":"`+foreign+`"}`), errToolScope)
		require.Empty(t, inner.called, "a refused call must not reach the tool")
	})
	t.Run("an environment on a later page passes", func(t *testing.T) {
		inner := &envLister{envs: []string{"a", "b", mine}, pages: 1}
		require.NoError(t, run(inner, `{"environment_id":"`+mine+`"}`))
		require.Equal(t, 3, inner.lists)
	})
	t.Run("a failed lookup refuses the call", func(t *testing.T) {
		inner := &envLister{listErr: context.DeadlineExceeded}
		require.Error(t, run(inner, `{"environment_id":"`+mine+`"}`))
		require.Empty(t, inner.called)
	})
	t.Run("calls without an environment_id do not look anything up", func(t *testing.T) {
		inner := &envLister{envs: []string{mine}}
		require.NoError(t, run(inner, `{"project_id":"`+project+`"}`))
		require.Zero(t, inner.lists)
	})
	t.Run("the listing is fetched once per session", func(t *testing.T) {
		inner := &envLister{envs: []string{mine}}
		s := scopeToolSession(inner, project, "")
		for range 3 {
			_, err := s.Run(context.Background(), "t", json.RawMessage(`{"environment_id":"`+mine+`"}`))
			require.NoError(t, err)
		}
		require.Equal(t, 1, inner.lists)
	})
}
