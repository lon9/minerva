package configrevision_test

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	configv1 "github.com/lon9/minerva/proto/paas/config/v1"
)

type fakeConfigServer struct {
	configv1.UnimplementedConfigServiceServer

	created *configv1.CreateConfigRevisionRequest
	listed  *configv1.ListConfigRevisionsRequest
	deleted *configv1.DeleteConfigRevisionRequest
	delErr  error
}

func (f *fakeConfigServer) CreateConfigRevision(_ context.Context, req *configv1.CreateConfigRevisionRequest) (*configv1.ConfigRevision, error) {
	f.created = req
	return &configv1.ConfigRevision{Name: req.ConfigName + "-3", ConfigName: req.ConfigName, Revision: 3}, nil
}

func (f *fakeConfigServer) GetConfigRevision(_ context.Context, req *configv1.GetConfigRevisionRequest) (*configv1.ConfigRevision, error) {
	return &configv1.ConfigRevision{
		Name: req.ConfigRevisionName, ConfigName: "app", Revision: 3,
		Data:         map[string]string{"LOG_LEVEL": "debug"},
		SecretRefs:   []*configv1.SecretRef{{Name: "TOKEN", Secret: "api-token", Version: 7}},
		DatabaseRefs: []*configv1.DatabaseRef{{Name: "DATABASE_URL", DatabaseId: "db-1", Key: "uri"}},
	}, nil
}

func (f *fakeConfigServer) ListConfigRevisions(_ context.Context, req *configv1.ListConfigRevisionsRequest) (*configv1.ListConfigRevisionsResponse, error) {
	f.listed = req
	return &configv1.ListConfigRevisionsResponse{ConfigRevisions: []*configv1.ConfigRevision{
		{Name: "app-2", ConfigName: "app", Revision: 2, SecretRefs: []*configv1.SecretRef{{Name: "A", Secret: "a", Version: 1}}},
	}}, nil
}

func (f *fakeConfigServer) DeleteConfigRevision(_ context.Context, req *configv1.DeleteConfigRevisionRequest) (*configv1.DeleteConfigRevisionResponse, error) {
	f.deleted = req
	if f.delErr != nil {
		return nil, f.delErr
	}
	return &configv1.DeleteConfigRevisionResponse{}, nil
}

func TestConfigsCreate_SendsDataSecretRefsAndDatabaseRefs(t *testing.T) {
	// Arrange
	fake := &fakeConfigServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execConfigCommand(t, f, stdout, "configs", "create", "app", "--project", "p-1", "--environment", "env-1",
		"--data", "LOG_LEVEL=debug", "--data", "URL=http://x?a=b",
		"--secret-ref", "PASSWORD=db-password:2",
		"--database-ref", "DATABASE_URL=db-1:uri")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\noutput:\n%s", err, stdout.String())
	}
	got := fake.created
	if got == nil || got.ProjectId != "p-1" || got.EnvironmentId != "env-1" || got.ConfigName != "app" {
		t.Fatalf("CreateConfigRevision got %+v", got)
	}
	if got.Data["LOG_LEVEL"] != "debug" || got.Data["URL"] != "http://x?a=b" {
		t.Errorf("data = %v", got.Data)
	}
	if len(got.SecretRefs) != 1 || got.SecretRefs[0].Name != "PASSWORD" || got.SecretRefs[0].Secret != "db-password" || got.SecretRefs[0].Version != 2 {
		t.Errorf("secret_refs = %v", got.SecretRefs)
	}
	if len(got.DatabaseRefs) != 1 || got.DatabaseRefs[0].Name != "DATABASE_URL" || got.DatabaseRefs[0].DatabaseId != "db-1" || got.DatabaseRefs[0].Key != "uri" {
		t.Errorf("database_refs = %v", got.DatabaseRefs)
	}
	if !strings.Contains(stdout.String(), "app-3") {
		t.Errorf("output = %q, want the created revision name app-3 (the value --config takes)", stdout.String())
	}
}

func TestConfigsCreate_SendsKVRefs(t *testing.T) {
	// Arrange
	fake := &fakeConfigServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execConfigCommand(t, f, stdout, "configs", "create", "app", "--project", "p-1", "--environment", "env-1",
		"--kv-ref", "REDIS_URL=kv-1:uri", "--kv-ref", "REDIS_CA=kv-1:ca.crt")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\noutput:\n%s", err, stdout.String())
	}
	got := fake.created.GetKvRefs()
	if len(got) != 2 || got[0].Name != "REDIS_URL" || got[0].KvStoreId != "kv-1" || got[0].Key != "uri" || got[1].Key != "ca.crt" {
		t.Errorf("kv_refs = %v", got)
	}
}

func TestConfigsCreate_RejectsBadInputBeforeCallingServer(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"data without equals", []string{"--data", "NOEQ"}, "--data"},
		{"secret-ref without a version", []string{"--secret-ref", "A=name"}, "--secret-ref"},
		{"secret-ref with version zero", []string{"--secret-ref", "A=name:0"}, "--secret-ref"},
		{"secret-ref with latest", []string{"--secret-ref", "A=name:latest"}, "--secret-ref"},
		{"secret-ref without equals", []string{"--secret-ref", "name:1"}, "--secret-ref"},
		{"database-ref without colon", []string{"--database-ref", "DATABASE_URL=db-1"}, "--database-ref"},
		{"database-ref without equals", []string{"--database-ref", "db-1:uri"}, "--database-ref"},
		{"kv-ref without colon", []string{"--kv-ref", "REDIS_URL=kv-1"}, "--kv-ref"},
		{"kv-ref without equals", []string{"--kv-ref", "kv-1:uri"}, "--kv-ref"},
		{"same name in database-ref and kv-ref", []string{"--database-ref", "X=db-1:uri", "--kv-ref", "X=kv-1:uri"}, "X"},
		{"same key in data and secret-ref", []string{"--data", "K=1", "--secret-ref", "K=name:1"}, "K"},
		{"nothing to store", nil, "at least one"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			fake := &fakeConfigServer{}
			f, stdout := newTestFactory(t, fake)
			args := append([]string{"configs", "create", "app", "--project", "p-1", "--environment", "env-1"}, tt.args...)

			// Act
			err := execConfigCommand(t, f, stdout, args...)

			// Assert
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one mentioning %q", err, tt.want)
			}
			if fake.created != nil {
				t.Errorf("server was called with %+v, want validation before the round trip", fake.created)
			}
		})
	}
}

func TestConfigsGet_ShowsDataAndReferences(t *testing.T) {
	// Arrange
	f, stdout := newTestFactory(t, &fakeConfigServer{})

	// Act
	err := execConfigCommand(t, f, stdout, "configs", "get", "app-3", "--project", "p-1", "--environment", "env-1")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	out := stdout.String()
	for _, want := range []string{"app-3", "LOG_LEVEL", "debug", "TOKEN", "api-token:7", "DATABASE_URL", "db-1"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}

func TestConfigsList_FiltersByConfigName(t *testing.T) {
	// Arrange
	fake := &fakeConfigServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execConfigCommand(t, f, stdout, "configs", "list", "--project", "p-1", "--environment", "env-1", "--config-name", "app")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if fake.listed.GetConfigName() != "app" || fake.listed.GetEnvironmentId() != "env-1" {
		t.Errorf("list request = %+v", fake.listed)
	}
	if !strings.Contains(stdout.String(), "app-2") {
		t.Errorf("output missing app-2:\n%s", stdout.String())
	}
}

func TestConfigsDelete_WithYesDeletesByName(t *testing.T) {
	// Arrange
	fake := &fakeConfigServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execConfigCommand(t, f, stdout, "configs", "delete", "app-2", "--project", "p-1", "--environment", "env-1", "--yes")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if fake.deleted == nil || fake.deleted.ConfigRevisionName != "app-2" || fake.deleted.ProjectId != "p-1" {
		t.Errorf("delete request = %+v", fake.deleted)
	}
}

func TestConfigsDelete_ReferencedRevisionShowsFriendlyError(t *testing.T) {
	// Arrange
	fake := &fakeConfigServer{delErr: status.Error(codes.FailedPrecondition, "referenced by release rel-1")}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execConfigCommand(t, f, stdout, "configs", "delete", "app-2", "--project", "p-1", "--environment", "env-1", "--yes")

	// Assert
	if err == nil || !strings.Contains(err.Error(), "rel-1") {
		t.Errorf("error = %v, want the server's reason (the referencing release)", err)
	}
}
