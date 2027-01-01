package database

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

// passwordBytes is the entropy of a rotated password; base64url-encoded it is 43 characters and
// needs no escaping in a URI.
const passwordBytes = 32

// ConnectionInfo is how to reach a Database from inside its Environment. It holds no password.
type ConnectionInfo struct {
	Host   string
	Port   int32
	DBName string
	User   string
	// CACert is the PEM CA that signs the server certificate (sslmode=verify-full).
	CACert string
	// URI has no password.
	URI string
}

// Credentials are the Database owner's login. Password is plaintext.
type Credentials struct {
	User     string
	Password string
	// URI embeds Password.
	URI string
}

// GetConnectionInfo returns the Database's endpoint, owner name and CA. It returns
// ErrCredentialsUnavailable until the Orchestrator has published the endpoint and CNPG has
// created the CA Secret.
func (s *Service) GetConnectionInfo(ctx context.Context, projectID, environmentID, databaseID string) (ConnectionInfo, error) {
	db, err := s.GetDatabase(ctx, projectID, environmentID, databaseID)
	if err != nil {
		return ConnectionInfo{}, err
	}
	endpoint := db.Status.Endpoint
	if endpoint == nil {
		return ConnectionInfo{}, fmt.Errorf("%w: the database has no endpoint yet", ErrCredentialsUnavailable)
	}
	ca, err := s.readSecret(ctx, db.Namespace, paasv1beta1.DatabaseCASecretName(db.Name))
	if err != nil {
		return ConnectionInfo{}, err
	}
	return ConnectionInfo{
		Host: endpoint.Host, Port: endpoint.Port,
		DBName: paasv1beta1.DatabaseOwnerName, User: paasv1beta1.DatabaseOwnerName,
		CACert: string(ca.Data["ca.crt"]),
		URI:    connectionURI(paasv1beta1.DatabaseOwnerName, "", endpoint),
	}, nil
}

// ReadDatabaseCredentials returns the owner's password. The caller (the Connect handler) audits
// every call.
func (s *Service) ReadDatabaseCredentials(ctx context.Context, projectID, environmentID, databaseID string) (Credentials, error) {
	db, err := s.GetDatabase(ctx, projectID, environmentID, databaseID)
	if err != nil {
		return Credentials{}, err
	}
	if db.Status.Endpoint == nil {
		return Credentials{}, fmt.Errorf("%w: the database has no endpoint yet", ErrCredentialsUnavailable)
	}
	secret, err := s.readSecret(ctx, db.Namespace, paasv1beta1.DatabaseAppSecretName(db.Name))
	if err != nil {
		return Credentials{}, err
	}
	user, password := string(secret.Data["username"]), string(secret.Data["password"])
	return Credentials{User: user, Password: password, URI: connectionURI(user, password, db.Status.Endpoint)}, nil
}

// RotateDatabaseCredentials replaces the owner's password in the CNPG-generated Secret. The
// DatabaseReconciler's managed role makes CNPG apply it to Postgres. The Secret repeats the
// password in uri, jdbc-uri and pgpass, so those are rewritten with it; a Pod that already read
// the old values keeps them until it restarts.
func (s *Service) RotateDatabaseCredentials(ctx context.Context, projectID, environmentID, databaseID string) error {
	db, err := s.GetDatabase(ctx, projectID, environmentID, databaseID)
	if err != nil {
		return err
	}
	secret, err := s.readSecret(ctx, db.Namespace, paasv1beta1.DatabaseAppSecretName(db.Name))
	if err != nil {
		return err
	}
	password, err := newPassword()
	if err != nil {
		return fmt.Errorf("database: generate password: %w", err)
	}
	if len(secret.Data["password"]) == 0 {
		return fmt.Errorf("%w: secret %s has no password", ErrCredentialsUnavailable, secret.Name)
	}
	secret.Data = withPassword(secret.Data, password)
	if err := s.client.Update(ctx, secret); err != nil {
		if apierrors.IsConflict(err) {
			return ErrConflict
		}
		return fmt.Errorf("database: update credentials of %s: %w", db.Name, err)
	}
	return nil
}

// ReferencingConfigRevisions names the ConfigRevisions of the Environment whose database_refs
// point at databaseID, in name order. It does not need the Database to exist, so it also serves
// the warning after DeleteDatabase.
func (s *Service) ReferencingConfigRevisions(ctx context.Context, projectID, environmentID, databaseID string) ([]string, error) {
	if err := validateScope(projectID, environmentID); err != nil {
		return nil, err
	}
	if err := validateDatabaseID(databaseID); err != nil {
		return nil, err
	}
	if err := s.requireOwnedEnvironment(ctx, projectID, environmentID); err != nil {
		return nil, err
	}
	var revisions paasv1beta1.ConfigRevisionList
	if err := s.client.List(ctx, &revisions, client.InNamespace(paasv1beta1.NamespaceName(environmentID))); err != nil {
		return nil, fmt.Errorf("database: list config revisions: %w", err)
	}
	var names []string
	for i := range revisions.Items {
		refs := revisions.Items[i].Spec.DatabaseRefs
		if slices.ContainsFunc(refs, func(r paasv1beta1.DatabaseRef) bool { return r.DatabaseID == databaseID }) {
			names = append(names, revisions.Items[i].Name)
		}
	}
	slices.Sort(names)
	return names, nil
}

// readSecret returns a CNPG-generated Secret, or ErrCredentialsUnavailable while CNPG has not
// created it.
func (s *Service) readSecret(ctx context.Context, namespace, name string) (*corev1.Secret, error) {
	var secret corev1.Secret
	err := s.client.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, &secret)
	if apierrors.IsNotFound(err) {
		return nil, fmt.Errorf("%w: secret %s does not exist yet", ErrCredentialsUnavailable, name)
	}
	if err != nil {
		return nil, fmt.Errorf("database: get secret %s: %w", name, err)
	}
	return &secret, nil
}

// connectionURI builds a verify-full URI. An empty password leaves the userinfo without one.
func connectionURI(user, password string, endpoint *paasv1beta1.DatabaseEndpoint) string {
	userinfo := url.User(user)
	if password != "" {
		userinfo = url.UserPassword(user, password)
	}
	u := url.URL{
		Scheme: "postgresql", User: userinfo,
		Host:     endpoint.Host + ":" + strconv.Itoa(int(endpoint.Port)),
		Path:     "/" + paasv1beta1.DatabaseOwnerName,
		RawQuery: "sslmode=verify-full",
	}
	return u.String()
}

func newPassword() (string, error) {
	b := make([]byte, passwordBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// derivedSecretKeys are the keys of CNPG's app Secret that repeat the password inside a larger
// value (a URI, a JDBC URL, a pgpass line).
var derivedSecretKeys = []string{"uri", "jdbc-uri", "pgpass"}

// withPassword returns a copy of the CNPG app Secret's data holding password. Every derived value
// is rewritten by replacing the old password where it appears, which keeps whatever format CNPG
// built it in.
func withPassword(data map[string][]byte, password string) map[string][]byte {
	old := string(data["password"])
	out := make(map[string][]byte, len(data))
	maps.Copy(out, data)
	for _, key := range derivedSecretKeys {
		if v, ok := data[key]; ok {
			out[key] = []byte(strings.ReplaceAll(string(v), old, password))
		}
	}
	out["password"] = []byte(password)
	return out
}
