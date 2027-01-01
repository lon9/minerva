package application_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/auditlog/auditlogtest"
	"github.com/lon9/minerva/pkg/githubapp"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	"github.com/lon9/minerva/services/application"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

type mintReq = applicationv1.MintGitHubInstallationTokenRequest

func mintServer(rec *auditlogtest.Recorder, creds *fakeCredentialGetter, minter *fakeTokenMinter) *application.PlatformServer {
	return application.NewPlatformServer(&fakeApplicationGetter{},
		application.WithGitHubTokens(creds, minter), application.WithPlatformAuditRecorder(rec))
}

func TestPlatformServer_MintGitHubInstallationToken_RecordsTheIssuanceWithoutTheToken(t *testing.T) {
	// Arrange
	rec := &auditlogtest.Recorder{}
	s := mintServer(rec, &fakeCredentialGetter{gc: githubAppCredential()},
		&fakeTokenMinter{tok: githubapp.Token{Value: "ghs_secret", ExpiresAt: time.Now().Add(time.Hour)}})

	// Act
	_, err := s.MintGitHubInstallationToken(connecttest.WithRequest(t, westContext(), buildRequest("build")))

	// Assert
	require.NoError(t, err)
	require.Len(t, rec.Events, 1)
	e := rec.Events[0]
	require.Equal(t, "application.githubinstallations.mintToken", e.Action)
	require.Equal(t, auditlog.OutcomeSuccess, e.Outcome)
	require.Equal(t, "proj-1", e.ProjectID)
	require.Equal(t, "7", e.ResourceID)
	require.Equal(t, "githubinstallation", e.ResourceType)
	require.Equal(t, auditlog.ActorServiceAccount, e.ActorType)
	require.NotEmpty(t, e.ActorID)
	require.Contains(t, e.Metadata, "gcr-aaaaaaaaaa")
	require.False(t, strings.Contains(e.Metadata, "ghs_secret"), "the token must never reach the audit trail")
}

func TestPlatformServer_MintGitHubInstallationToken_RecordsRefusalsAndFailures(t *testing.T) {
	cases := map[string]struct {
		credErr, mintErr error
		want             auditlog.Outcome
	}{
		"credential missing":      {credErr: application.ErrGitCredentialNotFound, want: auditlog.OutcomeDenied},
		"installation not linked": {mintErr: application.ErrGitHubInstallationNotFound, want: auditlog.OutcomeDenied},
		"installation suspended":  {mintErr: application.ErrGitHubInstallationUnavailable, want: auditlog.OutcomeDenied},
		"github outage":           {mintErr: application.ErrGitHubTemporarilyUnavailable, want: auditlog.OutcomeError},
		"unexpected":              {mintErr: errors.New("boom"), want: auditlog.OutcomeError},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			rec := &auditlogtest.Recorder{}
			s := mintServer(rec, &fakeCredentialGetter{gc: githubAppCredential(), err: tc.credErr}, &fakeTokenMinter{err: tc.mintErr})

			// Act
			_, err := s.MintGitHubInstallationToken(connecttest.WithRequest(t, westContext(), buildRequest("build")))

			// Assert
			require.Error(t, err)
			require.Len(t, rec.Events, 1)
			require.Equal(t, tc.want, rec.Events[0].Outcome)
			require.Equal(t, "proj-1", rec.Events[0].ProjectID)
		})
	}
}

func TestPlatformServer_MintGitHubInstallationToken_RecordsCallersThatMayNotMint(t *testing.T) {
	cases := map[string]struct {
		req       func() *mintReq
		wantActor auditlog.ActorType
	}{
		"a tenant user": {req: func() *mintReq {
			r := mintRequest()
			connecttest.Header(r).Set(forwardauth.HeaderPrincipalType, "user")
			connecttest.Header(r).Set(forwardauth.HeaderPrincipalID, "user-1")
			return r
		}, wantActor: auditlog.ActorUser},
		"another cluster's account": {req: func() *mintReq { return buildRequest("build-east") }, wantActor: auditlog.ActorServiceAccount},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			rec := &auditlogtest.Recorder{}
			minter := &fakeTokenMinter{}
			s := mintServer(rec, &fakeCredentialGetter{gc: githubAppCredential()}, minter)

			// Act
			_, err := s.MintGitHubInstallationToken(connecttest.WithRequest(t, westContext(), tc.req()))

			// Assert
			require.Error(t, err)
			require.Empty(t, minter.gotProject, "nothing is minted for a refused caller")
			require.Len(t, rec.Events, 1)
			require.Equal(t, auditlog.OutcomeDenied, rec.Events[0].Outcome)
			require.Equal(t, tc.wantActor, rec.Events[0].ActorType)
		})
	}
}
