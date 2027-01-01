package registry_test

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	registryv1 "github.com/lon9/minerva/proto/paas/registry/v1"
)

type fakeRegistryServer struct {
	registryv1.UnimplementedRegistryServiceServer

	listedRepos *registryv1.ListRepositoriesRequest
	listedTags  *registryv1.ListTagsRequest
	deletedRepo *registryv1.DeleteRepositoryRequest
	deletedTag  *registryv1.DeleteTagRequest
	listTagsErr error
}

func (f *fakeRegistryServer) ListRepositories(_ context.Context, req *registryv1.ListRepositoriesRequest) (*registryv1.ListRepositoriesResponse, error) {
	f.listedRepos = req
	return &registryv1.ListRepositoriesResponse{Repositories: []string{"api", "team/web"}}, nil
}

func (f *fakeRegistryServer) ListTags(_ context.Context, req *registryv1.ListTagsRequest) (*registryv1.ListTagsResponse, error) {
	f.listedTags = req
	if f.listTagsErr != nil {
		return nil, f.listTagsErr
	}
	return &registryv1.ListTagsResponse{Tags: []string{"v1", "latest"}}, nil
}

func (f *fakeRegistryServer) DeleteRepository(_ context.Context, req *registryv1.DeleteRepositoryRequest) (*registryv1.DeleteRepositoryResponse, error) {
	f.deletedRepo = req
	return &registryv1.DeleteRepositoryResponse{DeletedTagCount: 2}, nil
}

func (f *fakeRegistryServer) DeleteTag(_ context.Context, req *registryv1.DeleteTagRequest) (*registryv1.DeleteTagResponse, error) {
	f.deletedTag = req
	return &registryv1.DeleteTagResponse{}, nil
}

func TestRepositoriesList_SendsProjectAndPrintsNames(t *testing.T) {
	// Arrange
	fake := &fakeRegistryServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execRegistryCommand(t, f, stdout, "repositories", "list", "--project", "p-1")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\noutput:\n%s", err, stdout.String())
	}
	if fake.listedRepos == nil || fake.listedRepos.ProjectId != "p-1" {
		t.Fatalf("ListRepositories got %+v", fake.listedRepos)
	}
	for _, want := range []string{"NAME", "api", "team/web"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("output missing %q:\n%s", want, stdout.String())
		}
	}
}

func TestRepositoriesList_RequiresProjectFlag(t *testing.T) {
	// Arrange
	f, stdout := newTestFactory(t, &fakeRegistryServer{})

	// Act
	err := execRegistryCommand(t, f, stdout, "repositories", "list")

	// Assert
	if err == nil {
		t.Fatal("expected an error without --project")
	}
}

func TestRepositoriesDelete_YesFlagSkipsPromptAndDeletes(t *testing.T) {
	// Arrange
	fake := &fakeRegistryServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execRegistryCommand(t, f, stdout, "repositories", "delete", "api", "--project", "p-1", "--yes")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\noutput:\n%s", err, stdout.String())
	}
	if fake.deletedRepo == nil || fake.deletedRepo.ProjectId != "p-1" || fake.deletedRepo.RepositoryName != "api" {
		t.Fatalf("DeleteRepository got %+v", fake.deletedRepo)
	}
	if !strings.Contains(stdout.String(), "2 tag") {
		t.Errorf("output should report the deleted tag count:\n%s", stdout.String())
	}
}

func TestTagsList_SendsIdentifiersAndPrintsTags(t *testing.T) {
	// Arrange
	fake := &fakeRegistryServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execRegistryCommand(t, f, stdout, "repositories", "tags", "list", "api", "--project", "p-1")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\noutput:\n%s", err, stdout.String())
	}
	if fake.listedTags == nil || fake.listedTags.ProjectId != "p-1" || fake.listedTags.RepositoryName != "api" {
		t.Fatalf("ListTags got %+v", fake.listedTags)
	}
	for _, want := range []string{"TAG", "v1", "latest"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("output missing %q:\n%s", want, stdout.String())
		}
	}
}

func TestTagsList_ReportsNotFoundAsError(t *testing.T) {
	// Arrange
	fake := &fakeRegistryServer{listTagsErr: status.Error(codes.NotFound, "no such repository")}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execRegistryCommand(t, f, stdout, "repositories", "tags", "list", "nope", "--project", "p-1")

	// Assert
	if err == nil {
		t.Fatal("expected an error for a missing repository")
	}
}

func TestTagsDelete_YesFlagDeletesTag(t *testing.T) {
	// Arrange
	fake := &fakeRegistryServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execRegistryCommand(t, f, stdout, "repositories", "tags", "delete", "api", "v1", "--project", "p-1", "-y")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\noutput:\n%s", err, stdout.String())
	}
	got := fake.deletedTag
	if got == nil || got.ProjectId != "p-1" || got.RepositoryName != "api" || got.TagName != "v1" {
		t.Fatalf("DeleteTag got %+v", got)
	}
}

func TestRegistryLists_StopAtTheLimit(t *testing.T) {
	for name, args := range map[string][]string{
		"repositories": {"repositories", "list", "--project", "proj-1", "--limit", "1"},
		"tags":         {"repositories", "tags", "list", "api", "--project", "proj-1", "--limit", "1"},
	} {
		t.Run(name, func(t *testing.T) {
			f, stdout := newTestFactory(t, &fakeRegistryServer{})

			if err := execRegistryCommand(t, f, stdout, args...); err != nil {
				t.Fatalf("exec: %v\n%s", err, stdout.String())
			}

			if lines := strings.Split(strings.TrimSpace(stdout.String()), "\n"); len(lines) != 2 {
				t.Errorf("output = %q, want the header and one row", stdout.String())
			}
		})
	}
}
