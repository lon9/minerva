package codehost

import (
	"context"
	"testing"
)

func TestGitHubRemote(t *testing.T) {
	got := GitHubRemote("o/r", "tok")
	if got.URL != "https://github.com/o/r.git" || got.Token != "tok" {
		t.Errorf("remote = %+v", got)
	}
}

func TestRemoteNamesTheRepositoryWithItsToken(t *testing.T) {
	remote, err := NewGitHub("owner/name", "token").Remote(context.Background())

	if err != nil || remote != GitHubRemote("owner/name", "token") {
		t.Errorf("remote, err = %v, %v", remote, err)
	}
}
