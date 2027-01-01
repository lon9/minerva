package opfactory_test

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"

	"github.com/lon9/minerva/cli-operator/internal/opfactory"
	"github.com/lon9/minerva/cli/pkg/config"
	"github.com/lon9/minerva/sdk/go/auth"
)

func newRecordingGRPCServer(t *testing.T) (addr string, gotAuth *[]string) {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen: %v", err)
	}
	var recorded []string
	srv := grpc.NewServer(grpc.UnaryInterceptor(func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		if md, ok := metadata.FromIncomingContext(ctx); ok {
			recorded = md.Get("authorization")
		}
		return handler(ctx, req)
	}))
	healthpb.RegisterHealthServer(srv, health.NewServer())
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)
	return lis.Addr().String(), &recorded
}

func tokenEndpointStub(t *testing.T, accessToken string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": accessToken, "expires_in": 600})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestFactory_Client_AuthenticatesUsingActiveProfileAndPersistedServiceAccount(t *testing.T) {
	// Arrange
	addr, gotAuth := newRecordingGRPCServer(t)
	tokenSrv := tokenEndpointStub(t, "sa-token")

	configPath := filepath.Join(t.TempDir(), "config.yaml")
	if err := (&config.Store{Path: configPath}).CreateProfile("default", config.Profile{
		Endpoint: addr,
		TokenURL: tokenSrv.URL,
	}); err != nil {
		t.Fatalf("CreateProfile: %v", err)
	}
	credsPath := filepath.Join(t.TempDir(), "credentials.json")
	if err := (&auth.Store{Path: credsPath}).Save("default", auth.Credentials{
		ServiceAccountClientID:     "sa-id",
		ServiceAccountClientSecret: "sa-secret",
	}); err != nil {
		t.Fatalf("Save credentials: %v", err)
	}

	f := &opfactory.Factory{
		ConfigPath:      func() (string, error) { return configPath, nil },
		CredentialsPath: func() (string, error) { return credsPath, nil },
	}

	// Act
	client, err := f.Client(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("Client: %v", err)
	}
	defer client.Close()
	if _, err := healthpb.NewHealthClient(client.Conn()).Check(context.Background(), &healthpb.HealthCheckRequest{}); err != nil {
		t.Fatalf("Check: %v", err)
	}
	want := []string{"Bearer sa-token"}
	if len(*gotAuth) != 1 || (*gotAuth)[0] != want[0] {
		t.Errorf("server saw authorization metadata = %v, want %v", *gotAuth, want)
	}
}

func TestFactory_Client_ProfileOverrideTakesPriorityOverConfigDefault(t *testing.T) {
	// Arrange
	addrDefault, gotAuthDefault := newRecordingGRPCServer(t)
	addrOther, gotAuthOther := newRecordingGRPCServer(t)
	tokenSrv := tokenEndpointStub(t, "sa-token")

	configPath := filepath.Join(t.TempDir(), "config.yaml")
	store := &config.Store{Path: configPath}
	if err := store.CreateProfile("default", config.Profile{Endpoint: addrDefault, TokenURL: tokenSrv.URL}); err != nil {
		t.Fatalf("CreateProfile(default): %v", err)
	}
	if err := store.CreateProfile("other", config.Profile{Endpoint: addrOther, TokenURL: tokenSrv.URL}); err != nil {
		t.Fatalf("CreateProfile(other): %v", err)
	}
	credsPath := filepath.Join(t.TempDir(), "credentials.json")
	credStore := &auth.Store{Path: credsPath}
	saCreds := auth.Credentials{ServiceAccountClientID: "sa-id", ServiceAccountClientSecret: "sa-secret"}
	if err := credStore.Save("default", saCreds); err != nil {
		t.Fatalf("Save(default): %v", err)
	}
	if err := credStore.Save("other", saCreds); err != nil {
		t.Fatalf("Save(other): %v", err)
	}

	f := &opfactory.Factory{
		ConfigPath:      func() (string, error) { return configPath, nil },
		CredentialsPath: func() (string, error) { return credsPath, nil },
		Profile:         "other",
	}

	// Act
	client, err := f.Client(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("Client: %v", err)
	}
	defer client.Close()
	if _, err := healthpb.NewHealthClient(client.Conn()).Check(context.Background(), &healthpb.HealthCheckRequest{}); err != nil {
		t.Fatalf("Check: %v", err)
	}
	if len(*gotAuthOther) != 1 {
		t.Errorf("the 'other' profile's server saw %d calls, want 1", len(*gotAuthOther))
	}
	if len(*gotAuthDefault) != 0 {
		t.Errorf("the 'default' profile's server saw %d calls, want 0", len(*gotAuthDefault))
	}
}

func TestFactory_Client_MissingConfigFileReturnsHelpfulError(t *testing.T) {
	// Arrange
	f := &opfactory.Factory{
		ConfigPath:      func() (string, error) { return filepath.Join(t.TempDir(), "config.yaml"), nil },
		CredentialsPath: func() (string, error) { return filepath.Join(t.TempDir(), "credentials.json"), nil },
	}

	// Act
	_, err := f.Client(context.Background())

	// Assert
	if err == nil {
		t.Fatal("Client() with no config file: want error, got nil")
	}
}

func TestFactory_Client_UnknownProfileOverrideReturnsError(t *testing.T) {
	// Arrange
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	if err := (&config.Store{Path: configPath}).CreateProfile("default", config.Profile{Endpoint: "a.example.com:443"}); err != nil {
		t.Fatalf("CreateProfile: %v", err)
	}
	f := &opfactory.Factory{
		ConfigPath:      func() (string, error) { return configPath, nil },
		CredentialsPath: func() (string, error) { return filepath.Join(t.TempDir(), "credentials.json"), nil },
		Profile:         "no-such-profile",
	}

	// Act
	_, err := f.Client(context.Background())

	// Assert
	if err == nil {
		t.Fatal("Client() with an unknown --profile override: want error, got nil")
	}
}

func TestFactory_Client_NoDefaultProfileConfiguredReturnsError(t *testing.T) {
	// Arrange
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	if err := (&config.Store{Path: configPath}).Save(config.Config{}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	f := &opfactory.Factory{
		ConfigPath:      func() (string, error) { return configPath, nil },
		CredentialsPath: func() (string, error) { return filepath.Join(t.TempDir(), "credentials.json"), nil },
	}

	// Act
	_, err := f.Client(context.Background())

	// Assert
	if err == nil {
		t.Fatal("Client() with no default_profile and no override: want error, got nil")
	}
}

func TestFactory_IsInteractive_FalseForNonFileReader(t *testing.T) {
	// Arrange: a bytes/strings-backed IOStreams.In (as tests substitute)
	// is never a terminal, mirroring cmdutil.Factory's own precedent.
	f := &opfactory.Factory{}

	// Act
	got := f.IsInteractive()

	// Assert
	if got {
		t.Errorf("IsInteractive() = true for a zero-value Factory (nil IOStreams.In), want false")
	}
}
