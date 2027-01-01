package workloadidentity

import (
	"context"
	"errors"
	"testing"
)

const (
	agentEnvID     = "0b7d6f3e-2c1a-4f5e-9a41-6f1d2c3b4a59"
	agentProjectID = "11111111-2222-4333-8444-555555555555"
	agentIssuer    = "https://kubernetes.default.svc.wl2"
)

type fakeAgentVerifier struct {
	token VerifiedToken
	err   error
}

func (f fakeAgentVerifier) Verify(string) (VerifiedToken, error) { return f.token, f.err }

type fakeClusterOfIssuer map[string]string

func (f fakeClusterOfIssuer) ClusterForIssuer(_ context.Context, issuer string) (string, error) {
	c, ok := f[issuer]
	if !ok {
		return "", ErrUnknownCluster
	}
	return c, nil
}

type fakeEnvironmentLookup struct {
	placements map[string]EnvironmentPlacement
	err        error
	asked      []string
}

func (f *fakeEnvironmentLookup) LookupEnvironment(_ context.Context, id string) (EnvironmentPlacement, error) {
	f.asked = append(f.asked, id)
	if f.err != nil {
		return EnvironmentPlacement{}, f.err
	}
	p, ok := f.placements[id]
	if !ok {
		return EnvironmentPlacement{}, ErrEnvironmentNotFound
	}
	return p, nil
}

func newAgentResolver(token VerifiedToken, verr error, env *fakeEnvironmentLookup) *ProjectAgentResolver {
	return NewProjectAgentResolver(
		fakeAgentVerifier{token: token, err: verr},
		fakeClusterOfIssuer{agentIssuer: "wl2"},
		env,
	)
}

func validAgentToken() VerifiedToken {
	return VerifiedToken{Issuer: agentIssuer, Subject: "system:serviceaccount:env-" + agentEnvID + ":web"}
}

func TestProjectAgentResolver_DerivesAgentWhenTokenClusterMatchesPlacement(t *testing.T) {
	// Arrange
	env := &fakeEnvironmentLookup{placements: map[string]EnvironmentPlacement{
		agentEnvID: {ProjectID: agentProjectID, ClusterID: "wl2"},
	}}
	r := newAgentResolver(validAgentToken(), nil, env)

	// Act
	got, err := r.Resolve(context.Background(), "tok")

	// Assert
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	want := ProjectAgent{ProjectID: agentProjectID, ClusterID: "wl2", Namespace: "env-" + agentEnvID, ServiceAccount: "web"}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if got.Principal() != "project-agent:"+agentProjectID {
		t.Fatalf("Principal() = %q", got.Principal())
	}
}

func TestProjectAgentResolver_RejectsEnvironmentPlacedOnAnotherCluster(t *testing.T) {
	// Arrange: a compromised cluster claims a namespace of a Project placed elsewhere.
	env := &fakeEnvironmentLookup{placements: map[string]EnvironmentPlacement{
		agentEnvID: {ProjectID: agentProjectID, ClusterID: "default"},
	}}
	r := newAgentResolver(validAgentToken(), nil, env)

	// Act
	_, err := r.Resolve(context.Background(), "tok")

	// Assert
	if !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("err = %v, want ErrUnauthenticated", err)
	}
}

func TestProjectAgentResolver_RejectsMalformedSubjectsAndNamespaces(t *testing.T) {
	for name, sub := range map[string]string{
		"not a service account":   "user:alice",
		"kube-system namespace":   "system:serviceaccount:kube-system:default",
		"env prefix without uuid": "system:serviceaccount:env-notauuid:web",
		"uppercase uuid":          "system:serviceaccount:env-0B7D6F3E-2C1A-4F5E-9A41-6F1D2C3B4A59:web",
		"missing service account": "system:serviceaccount:env-" + agentEnvID,
		"extra segment":           "system:serviceaccount:env-" + agentEnvID + ":web:x",
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			env := &fakeEnvironmentLookup{placements: map[string]EnvironmentPlacement{
				agentEnvID: {ProjectID: agentProjectID, ClusterID: "wl2"},
			}}
			r := newAgentResolver(VerifiedToken{Issuer: agentIssuer, Subject: sub}, nil, env)

			// Act
			_, err := r.Resolve(context.Background(), "tok")

			// Assert
			if !errors.Is(err, ErrUnauthenticated) {
				t.Fatalf("err = %v, want ErrUnauthenticated", err)
			}
			if len(env.asked) != 0 {
				t.Fatalf("environment looked up for a malformed subject: %v", env.asked)
			}
		})
	}
}

func TestProjectAgentResolver_FailsClosedOnUnverifiableTokenUnknownIssuerOrMissingEnvironment(t *testing.T) {
	env := &fakeEnvironmentLookup{placements: map[string]EnvironmentPlacement{}}
	cases := map[string]*ProjectAgentResolver{
		"bad token": newAgentResolver(VerifiedToken{}, ErrInvalidToken, env),
		"unknown issuer": NewProjectAgentResolver(
			fakeAgentVerifier{token: validAgentToken()}, fakeClusterOfIssuer{}, env),
		"deleted environment": newAgentResolver(validAgentToken(), nil, env),
	}
	for name, r := range cases {
		t.Run(name, func(t *testing.T) {
			// Act
			_, err := r.Resolve(context.Background(), "tok")

			// Assert
			if !errors.Is(err, ErrUnauthenticated) {
				t.Fatalf("err = %v, want ErrUnauthenticated", err)
			}
		})
	}
}

func TestProjectAgentResolver_UpstreamFailureIsNotUnauthenticated(t *testing.T) {
	// Arrange
	env := &fakeEnvironmentLookup{err: errors.New("project service down")}
	r := newAgentResolver(validAgentToken(), nil, env)

	// Act
	_, err := r.Resolve(context.Background(), "tok")

	// Assert
	if err == nil || errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("err = %v, want a non-unauthenticated upstream error", err)
	}
}
