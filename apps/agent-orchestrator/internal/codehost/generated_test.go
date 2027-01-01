package codehost

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestAPullRequestIsReadFileByFile(t *testing.T) {
	host, _ := newMergeForge(t, map[string]string{
		"GET /pulls/7": pullAnswer("2"),
		"GET /pulls/7/files": `[{"filename":"gen/a","changes":900},
			{"filename":"b","previous_filename":"old","changes":5,"patch":"@@"}]`,
	})

	got, err := host.PullState(context.Background(), 7)

	if err != nil {
		t.Fatal(err)
	}
	want := []PullFile{{Path: "gen/a", Lines: 900, NoText: true}, {Path: "b", Previous: "old", Lines: 5}}
	if !slices.Equal(got.Listed, want) {
		t.Errorf("listed = %+v", got.Listed)
	}
}

func TestThePullRequestNamesWhatWasNotReviewed(t *testing.T) {
	for name, generated := range map[string][]string{"some": {"gen/a\nb"}, "none": nil} {
		var sent map[string]any
		host := fakeGitHub(t, func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewDecoder(r.Body).Decode(&sent)
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"html_url":"https://github.com/o/r/pull/7"}`)
		})
		asked := request
		asked.Generated = generated

		if _, err := host.OpenPullRequest(context.Background(), asked); err != nil {
			t.Fatal(err)
		}

		body, _ := sent["body"].(string)
		if got := strings.Contains(body, "### Generated files"); got != (generated != nil) {
			t.Errorf("%s: body = %q", name, body)
		}
		if generated != nil && !strings.Contains(body, "gen/a b\n") {
			t.Errorf("%s: a path must stay on one line: %q", name, body)
		}
	}
}

func TestALongListOfGeneratedFilesIsCut(t *testing.T) {
	paths := make([]string, 100)
	for i := range paths {
		paths[i] = strings.Repeat("p", 400)
	}
	var body strings.Builder

	describeGenerated(&body, paths)

	if body.Len() > 20_000 || !strings.Contains(body.String(), "and 50 more") {
		t.Errorf("%d bytes", body.Len())
	}
}
