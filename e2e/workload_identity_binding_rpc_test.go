package e2e

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"fmt"
	"net"
	"net/http"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/golang-jwt/jwt/v5"
	"google.golang.org/grpc"

	"github.com/lon9/minerva/db/dbtest"
	"github.com/lon9/minerva/db/repo"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/admin"
	"github.com/lon9/minerva/services/iam/admin/hydralogin"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/iam/workloadidentity"
)

// denyingChecker allows every permission except the listed keys.
type denyingChecker struct{ denied map[string]bool }

func (d *denyingChecker) CheckPermission(_ context.Context, in *iamv1.CheckPermissionRequest, _ ...grpc.CallOption) (*iamv1.CheckPermissionResponse, error) {
	return &iamv1.CheckPermissionResponse{Allowed: !d.denied[in.GetPermissionKey()]}, nil
}

// ListEffectivePermissions is unused: no delegation check runs here.
func (*denyingChecker) ListEffectivePermissions(context.Context, *iamv1.ListEffectivePermissionsRequest, ...grpc.CallOption) (*iamv1.ListEffectivePermissionsResponse, error) {
	return &iamv1.ListEffectivePermissionsResponse{}, nil
}

// workloadOwnership stands in for Application Service's VerifyApplicationOwnership
// and VerifyJobOwnership: it owns exactly the listed Application and Job ids.
type workloadOwnership struct{ applications, jobs map[string]bool }

func (o workloadOwnership) VerifyApplicationOwnership(_ context.Context, _, _, applicationID string) (string, error) {
	if o.applications[applicationID] {
		return e2eCluster, nil
	}
	return "", admin.ErrApplicationNotOwned
}

func (o workloadOwnership) VerifyJobOwnership(_ context.Context, _, _, jobID string) (string, error) {
	if o.jobs[jobID] {
		return e2eCluster, nil
	}
	return "", admin.ErrJobNotOwned
}

func callerHeaders[T any](req *T) *T {
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "e2e-project-admin")
	return req
}

// TestWorkloadIdentityBindingRPCs_RealPostgresAndHydra drives the three
// WorkloadIdentityBinding RPCs of IamAdminService against a real Postgres and a
// real Hydra: only the RPC path (permission check, ownership check, subject
// built by IAM) decides whether the Application's projected token can be
// exchanged for the ServiceAccount's access token.
func TestWorkloadIdentityBindingRPCs_RealPostgresAndHydra(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	serviceAccountRepo := repo.NewServiceAccountRepository(pool)
	bindingRepo := repo.NewWorkloadIdentityBindingRepository(pool)

	port := freePort(t)
	hydra := startHydra(t, ctx, hydraTokenHookURL(port), fmt.Sprintf("http://127.0.0.1:%d", port), "")
	registerJWTBearerClient(t, hydra.AdminBaseURL)

	mux := http.NewServeMux()
	mux.Handle("POST /iam/token-hook", &hydralogin.TokenHookHandler{
		Accounts: serviceAccountRepo, Operators: repo.NewPlatformOperatorRepository(pool),
		TrustedServices: repo.NewTrustedSystemServiceRepository(pool), WorkloadBindings: bindingRepo,
	})
	lis, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv := &http.Server{Handler: mux}
	go srv.Serve(lis)
	t.Cleanup(func() { srv.Close() })

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	trust := workloadidentity.NewHydraTrust(http.DefaultClient, hydra.AdminBaseURL, staticIssuerJWK{rsaPublicJWK(t, &key.PublicKey)})
	// Hydra's jwt-bearer grant needs the assertion's aud to be its token URL,
	// and a projected token carries one aud, so that URL is also the binding's
	// audience (cmd/iam-admin derives it the same way).
	tokenURL := hydra.PublicBaseURL + "/oauth2/token"
	store := workloadidentity.NewPostgresStore(bindingRepo)
	bindingService := workloadidentity.NewBindingService(store, trust, onlyIssuer(e2eWorkloadIssuer), tokenURL)

	projectID := uuid.New().String()
	accountService := admin.NewServiceAccountService(serviceAccountRepo, nil)
	account, err := accountService.CreateWithoutCredentials(ctx, projectID, "workload-rpc", nil)
	if err != nil {
		t.Fatalf("create service account: %v", err)
	}
	checker := &denyingChecker{denied: map[string]bool{}}
	server := admin.NewServer(nil, accountService, nil, nil, nil, nil, nil, nil, checker,
		admin.WithWorkloadIdentityBindings(bindingService,
			workloadOwnership{applications: map[string]bool{"app1": true}, jobs: map[string]bool{"job1": true}}, nil))

	const environmentID = "e2e"
	const subject = "system:serviceaccount:env-e2e:app1"
	create := func(applicationID string) (*iamv1.WorkloadIdentityBinding, error) {
		return server.CreateWorkloadIdentityBinding(connecttest.WithRequest(t, ctx, callerHeaders(&iamv1.CreateWorkloadIdentityBindingRequest{
			ProjectId: projectID, ServiceAccountId: account.ID, EnvironmentId: environmentID, ApplicationId: applicationID,
		})))
	}

	// The whole ExchangeService (verify, binding lookup, audience match, Hydra),
	// not just the Hydra call, so an audience the two halves disagree on fails here.
	verifier := workloadidentity.NewTokenVerifier(workloadidentity.TokenVerifierConfig{
		Keyfunc:  func(*jwt.Token) (any, error) { return &key.PublicKey, nil },
		Issuer:   e2eWorkloadIssuer,
		Audience: tokenURL,
	})
	exchanger := workloadidentity.NewExchangeService(verifier, store,
		workloadidentity.NewHydraExchanger(http.DefaultClient, hydra.PublicBaseURL, e2eWorkloadClientID, e2eWorkloadSecret, e2eAudience))
	// Hydra rejects a reused jti, so each exchange gets a fresh assertion.
	exchange := func(sub string) (workloadidentity.AccessToken, error) {
		now := time.Now()
		tok := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
			"iss": e2eWorkloadIssuer, "sub": sub, "aud": tokenURL,
			"iat": now.Unix(), "exp": now.Add(10 * time.Minute).Unix(), "jti": uuid.New().String(),
		})
		tok.Header["kid"] = e2eWorkloadKID
		signed, err := tok.SignedString(key)
		if err != nil {
			t.Fatalf("sign assertion: %v", err)
		}
		return exchanger.Exchange(ctx, signed)
	}
	requireCode := func(t *testing.T, err error, want connect.Code) {
		t.Helper()
		var connectErr *connect.Error
		if !errors.As(err, &connectErr) || connectErr.Code() != want {
			t.Fatalf("err = %v, want connect code %v", err, want)
		}
	}

	t.Run("caller without the create permission binds nothing", func(t *testing.T) {
		checker.denied[admin.PermissionWorkloadIdentityBindingCreate] = true
		defer delete(checker.denied, admin.PermissionWorkloadIdentityBindingCreate)

		_, err := create("app1")

		requireCode(t, err, connect.CodePermissionDenied)
		if _, err := exchange(subject); err == nil {
			t.Error("exchange succeeded although the binding was denied")
		}
	})

	t.Run("an application of another project cannot be bound", func(t *testing.T) {
		_, err := create("app2")

		requireCode(t, err, connect.CodeNotFound)
		if _, err := exchange("system:serviceaccount:env-e2e:app2"); err == nil {
			t.Error("exchange succeeded for an application that failed the ownership check")
		}
	})

	var bindingID string
	t.Run("create makes the application's token exchangeable for the service account", func(t *testing.T) {
		resp, err := create("app1")
		if err != nil {
			t.Fatalf("CreateWorkloadIdentityBinding: %v", err)
		}
		bindingID = resp.GetWorkloadIdentityBindingId()
		if resp.GetSubject() != subject {
			t.Errorf("subject = %q, want %q", resp.GetSubject(), subject)
		}

		got, err := exchange(subject)
		if err != nil {
			t.Fatalf("Exchange: %v", err)
		}
		ext := accessTokenExt(t, got.Value)
		if ext["principal_type"] != "service_account" || ext["principal_id"] != account.ID {
			t.Errorf("ext = %v, want principal_type=service_account principal_id=%s", ext, account.ID)
		}
		if aud := accessTokenAudience(t, got.Value); !slices.Contains(aud, e2eAudience) {
			t.Errorf("access token aud = %v, want it to contain %q (the gateway rejects anything else)", aud, e2eAudience)
		}
	})

	t.Run("binding the same application twice is AlreadyExists", func(t *testing.T) {
		_, err := create("app1")

		requireCode(t, err, connect.CodeAlreadyExists)
	})

	t.Run("list returns the binding", func(t *testing.T) {
		resp, err := server.ListWorkloadIdentityBindings(connecttest.WithRequest(t, ctx, callerHeaders(&iamv1.ListWorkloadIdentityBindingsRequest{
			ProjectId: projectID, ServiceAccountId: account.ID,
		})))
		if err != nil {
			t.Fatalf("ListWorkloadIdentityBindings: %v", err)
		}
		if got := resp.GetBindings(); len(got) != 1 || got[0].GetWorkloadIdentityBindingId() != bindingID || got[0].GetSubject() != subject {
			t.Errorf("bindings = %v, want the one created binding", got)
		}
	})

	t.Run("delete revokes the exchange", func(t *testing.T) {
		if _, err := server.DeleteWorkloadIdentityBinding(connecttest.WithRequest(t, ctx, callerHeaders(&iamv1.DeleteWorkloadIdentityBindingRequest{WorkloadIdentityBindingId: bindingID}))); err != nil {
			t.Fatalf("DeleteWorkloadIdentityBinding: %v", err)
		}

		if _, err := exchange(subject); err == nil {
			t.Error("exchange still succeeds after the binding was deleted")
		}
	})

	createJob := func(jobID string) (*iamv1.WorkloadIdentityBinding, error) {
		return server.CreateWorkloadIdentityBinding(connecttest.WithRequest(t, ctx, callerHeaders(&iamv1.CreateWorkloadIdentityBindingRequest{
			ProjectId: projectID, ServiceAccountId: account.ID, EnvironmentId: environmentID, JobId: jobID,
		})))
	}

	t.Run("a job of another project cannot be bound", func(t *testing.T) {
		_, err := createJob("job2")

		requireCode(t, err, connect.CodeNotFound)
		if _, err := exchange("system:serviceaccount:env-e2e:job2"); err == nil {
			t.Error("exchange succeeded for a job that failed the ownership check")
		}
	})

	t.Run("naming an application and a job at once binds nothing", func(t *testing.T) {
		_, err := server.CreateWorkloadIdentityBinding(connecttest.WithRequest(t, ctx, callerHeaders(&iamv1.CreateWorkloadIdentityBindingRequest{
			ProjectId: projectID, ServiceAccountId: account.ID, EnvironmentId: environmentID, ApplicationId: "app1", JobId: "job1",
		})))

		requireCode(t, err, connect.CodeInvalidArgument)
		if _, err := exchange("system:serviceaccount:env-e2e:job1"); err == nil {
			t.Error("exchange succeeded although the request was rejected")
		}
	})

	t.Run("create makes the job's token exchangeable for the service account", func(t *testing.T) {
		const jobSubject = "system:serviceaccount:env-e2e:job1"

		resp, err := createJob("job1")
		if err != nil {
			t.Fatalf("CreateWorkloadIdentityBinding(job): %v", err)
		}

		if resp.GetSubject() != jobSubject {
			t.Errorf("subject = %q, want %q", resp.GetSubject(), jobSubject)
		}
		got, err := exchange(jobSubject)
		if err != nil {
			t.Fatalf("Exchange: %v", err)
		}
		if ext := accessTokenExt(t, got.Value); ext["principal_type"] != "service_account" || ext["principal_id"] != account.ID {
			t.Errorf("ext = %v, want principal_type=service_account principal_id=%s", ext, account.ID)
		}
	})
}
