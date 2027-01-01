package iam_test

import (
	"context"
	"strings"
	"testing"

	"github.com/lon9/minerva/cli/pkg/clitest"
	"github.com/lon9/minerva/cli/pkg/iam"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

type fakeServiceAccountAdmin struct {
	iamv1.UnimplementedIamAdminServiceServer

	created                *iamv1.ServiceAccount
	gotProjectID           string
	createdSkipCredentials bool
	deletedID              string
	rotatedID              string
	serviceAccount         *iamv1.ServiceAccount
}

func (f *fakeServiceAccountAdmin) CreateServiceAccount(ctx context.Context, req *iamv1.CreateServiceAccountRequest) (*iamv1.CreateServiceAccountResponse, error) {
	f.created = &iamv1.ServiceAccount{ServiceAccountId: "sa-1", ProjectId: req.ProjectId, Name: req.Name}
	f.createdSkipCredentials = req.SkipClientCredentials
	if req.SkipClientCredentials {
		return &iamv1.CreateServiceAccountResponse{ServiceAccount: f.created}, nil
	}
	return &iamv1.CreateServiceAccountResponse{
		ServiceAccount: f.created,
		ClientId:       "hydra-client-1",
		ClientSecret:   "hydra-secret-1",
	}, nil
}

func (f *fakeServiceAccountAdmin) GetServiceAccount(ctx context.Context, req *iamv1.GetServiceAccountRequest) (*iamv1.ServiceAccount, error) {
	return f.serviceAccount, nil
}

func (f *fakeServiceAccountAdmin) ListServiceAccounts(ctx context.Context, req *iamv1.ListServiceAccountsRequest) (*iamv1.ListServiceAccountsResponse, error) {
	f.gotProjectID = req.ProjectId
	return &iamv1.ListServiceAccountsResponse{ServiceAccounts: []*iamv1.ServiceAccount{
		{ServiceAccountId: "sa-1", ProjectId: req.ProjectId, Name: "one"},
		{ServiceAccountId: "sa-2", ProjectId: req.ProjectId, Name: "two"},
	}}, nil
}

func (f *fakeServiceAccountAdmin) DeleteServiceAccount(ctx context.Context, req *iamv1.DeleteServiceAccountRequest) (*iamv1.DeleteServiceAccountResponse, error) {
	f.deletedID = req.ServiceAccountId
	return &iamv1.DeleteServiceAccountResponse{}, nil
}

func (f *fakeServiceAccountAdmin) RotateServiceAccountKey(ctx context.Context, req *iamv1.RotateServiceAccountKeyRequest) (*iamv1.RotateServiceAccountKeyResponse, error) {
	f.rotatedID = req.ServiceAccountId
	return &iamv1.RotateServiceAccountKeyResponse{ClientId: "hydra-client-1", ClientSecret: "rotated-secret"}, nil
}

func TestServiceAccountsCreate_PrintsSecretOnce(t *testing.T) {
	// Arrange
	fake := &fakeServiceAccountAdmin{}
	f, stdout := newTestFactory(t, fake, nil)

	// Act
	err := execIAMCommand(t, f, stdout, "iam", "service-accounts", "create", "--project", "proj-1", "--name", "ci-bot")

	// Assert
	if err != nil {
		t.Fatalf("execIAMCommand: %v\noutput:\n%s", err, stdout.String())
	}
	if fake.created == nil || fake.created.ProjectId != "proj-1" || fake.created.Name != "ci-bot" {
		t.Errorf("CreateServiceAccount got %+v, want project proj-1 name ci-bot", fake.created)
	}
	if !strings.Contains(stdout.String(), "hydra-secret-1") {
		t.Errorf("output = %q, want the one-time client_secret", stdout.String())
	}
}

func TestServiceAccountsCreate_NoClientCredentialsSkipsTheSecretAndPointsAtWorkloadIdentity(t *testing.T) {
	// Arrange
	fake := &fakeServiceAccountAdmin{}
	f, stdout := newTestFactory(t, fake, nil)

	// Act
	err := execIAMCommand(t, f, stdout, "iam", "service-accounts", "create", "--project", "proj-1", "--name", "wi-only", "--no-client-credentials")

	// Assert
	if err != nil {
		t.Fatalf("execIAMCommand: %v\noutput:\n%s", err, stdout.String())
	}
	if !fake.createdSkipCredentials {
		t.Error("CreateServiceAccount request did not set skip_client_credentials")
	}
	out := stdout.String()
	if strings.Contains(out, "client_secret") || strings.Contains(out, "client_id") {
		t.Errorf("output = %q, want no client credentials section", out)
	}
	if !strings.Contains(out, "workload-identity-bindings") {
		t.Errorf("output = %q, want a hint to attach a workload identity binding", out)
	}
}

func TestServiceAccountsCreate_RequiresProjectAndName(t *testing.T) {
	// Arrange
	f, stdout := newTestFactory(t, &fakeServiceAccountAdmin{}, nil)

	// Act
	err := execIAMCommand(t, f, stdout, "iam", "service-accounts", "create")

	// Assert
	if err == nil {
		t.Fatal("create without --project/--name: want error, got nil")
	}
}

func TestServiceAccountsGet_PrintsServiceAccount(t *testing.T) {
	// Arrange
	fake := &fakeServiceAccountAdmin{serviceAccount: &iamv1.ServiceAccount{ServiceAccountId: "sa-1", ProjectId: "proj-1", Name: "ci-bot"}}
	f, stdout := newTestFactory(t, fake, nil)

	// Act
	err := execIAMCommand(t, f, stdout, "iam", "service-accounts", "get", "sa-1")

	// Assert
	if err != nil {
		t.Fatalf("execIAMCommand: %v", err)
	}
	if !strings.Contains(stdout.String(), "ci-bot") {
		t.Errorf("output = %q, want the service account's name", stdout.String())
	}
}

func TestServiceAccountsList_RendersAllResultsAsTable(t *testing.T) {
	// Arrange
	fake := &fakeServiceAccountAdmin{}
	f, stdout := newTestFactory(t, fake, nil)

	// Act
	err := execIAMCommand(t, f, stdout, "iam", "service-accounts", "list", "--project", "proj-1")

	// Assert
	if err != nil {
		t.Fatalf("execIAMCommand: %v", err)
	}
	if fake.gotProjectID != "proj-1" {
		t.Errorf("ListServiceAccounts saw project_id = %q, want proj-1", fake.gotProjectID)
	}
	if !strings.Contains(stdout.String(), "sa-1") || !strings.Contains(stdout.String(), "sa-2") {
		t.Errorf("output = %q, want both service accounts listed", stdout.String())
	}
}

func TestServiceAccountsList_LimitTruncatesResults(t *testing.T) {
	// Arrange
	fake := &fakeServiceAccountAdmin{}
	f, stdout := newTestFactory(t, fake, nil)

	// Act
	err := execIAMCommand(t, f, stdout, "iam", "service-accounts", "list", "--project", "proj-1", "--limit", "1")

	// Assert
	if err != nil {
		t.Fatalf("execIAMCommand: %v", err)
	}
	if strings.Contains(stdout.String(), "sa-2") {
		t.Errorf("output = %q, want only 1 result with --limit=1", stdout.String())
	}
	if !strings.Contains(stdout.String(), "sa-1") {
		t.Errorf("output = %q, want sa-1 present", stdout.String())
	}
}

func TestServiceAccountsDelete_NonInteractiveDeletesWithoutPrompt(t *testing.T) {
	// Arrange: the test Factory's stdin is not a *os.File, so
	// f.IsInteractive() is false and Confirm auto-skips the prompt.
	fake := &fakeServiceAccountAdmin{}
	f, stdout := newTestFactory(t, fake, nil)

	// Act
	err := execIAMCommand(t, f, stdout, "iam", "service-accounts", "delete", "sa-1", "--yes")

	// Assert
	if err != nil {
		t.Fatalf("execIAMCommand: %v", err)
	}
	if fake.deletedID != "sa-1" {
		t.Errorf("DeleteServiceAccount id = %q, want sa-1", fake.deletedID)
	}
	if strings.Contains(stdout.String(), "[y/N]") {
		t.Errorf("output = %q, want no interactive prompt in a non-TTY test run", stdout.String())
	}
}

func TestServiceAccountsRotateKey_PrintsNewSecret(t *testing.T) {
	// Arrange
	fake := &fakeServiceAccountAdmin{}
	f, stdout := newTestFactory(t, fake, nil)

	// Act
	err := execIAMCommand(t, f, stdout, "iam", "service-accounts", "rotate-key", "sa-1")

	// Assert
	if err != nil {
		t.Fatalf("execIAMCommand: %v", err)
	}
	if fake.rotatedID != "sa-1" {
		t.Errorf("RotateServiceAccountKey id = %q, want sa-1", fake.rotatedID)
	}
	if !strings.Contains(stdout.String(), "rotated-secret") {
		t.Errorf("output = %q, want the new client_secret", stdout.String())
	}
}

// The secret is shown once: a script gets it in the document, and stderr, which is often logged,
// never holds it.
func TestServiceAccounts_JSONHoldsTheSecretAndStderrDoesNot(t *testing.T) {
	for _, tt := range []struct {
		args   []string
		secret string
	}{
		{[]string{"iam", "service-accounts", "create", "--project", "proj-1", "--name", "ci-bot"}, "hydra-secret-1"},
		{[]string{"iam", "service-accounts", "rotate-key", "sa-1"}, "rotated-secret"},
	} {
		t.Run(tt.args[2], func(t *testing.T) {
			f, _ := newTestFactory(t, &fakeServiceAccountAdmin{}, nil)

			stdout, stderr, err := clitest.ExecSplit(clitest.NewRootCmd(iam.NewCommand(f)), append(tt.args, "-o", "json")...)

			if err != nil {
				t.Fatalf("err = %v", err)
			}
			if doc := clitest.Document(t, stdout); doc["clientSecret"] != tt.secret {
				t.Errorf("document = %v", doc)
			}
			if strings.Contains(stderr, tt.secret) || !strings.Contains(stderr, "store it now") {
				t.Errorf("stderr = %q", stderr)
			}
		})
	}
}
