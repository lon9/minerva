package kv

import (
	"context"
	"errors"
	"fmt"
	"slices"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/kvsecret"
)

// secrets are the two Secrets of one KVStore.
type secrets struct{ conn, server *corev1.Secret }

// GetConnectionInfo returns the endpoint, user and CA of the KVStore, never the password. It
// returns ErrCredentialsUnavailable until the Secrets exist.
func (s *Service) GetConnectionInfo(ctx context.Context, projectID, environmentID, kvID string) (ConnectionInfo, error) {
	kv, err := s.GetKVStore(ctx, projectID, environmentID, kvID)
	if err != nil {
		return ConnectionInfo{}, err
	}
	conn, err := s.readSecret(ctx, kv.Namespace, kvsecret.ConnSecretName(kv.Name))
	if err != nil {
		return ConnectionInfo{}, err
	}
	store := storeOf(kv)
	return ConnectionInfo{
		Host: store.Host(), Port: kvsecret.Port, User: kvsecret.UserName,
		CACert: string(conn.Data[kvsecret.KeyCA]), URI: store.URI(""),
	}, nil
}

// ReadKVCredentials returns the password. The caller (the Connect handler) audits every call.
func (s *Service) ReadKVCredentials(ctx context.Context, projectID, environmentID, kvID string) (Credentials, error) {
	kv, err := s.GetKVStore(ctx, projectID, environmentID, kvID)
	if err != nil {
		return Credentials{}, err
	}
	conn, err := s.readSecret(ctx, kv.Namespace, kvsecret.ConnSecretName(kv.Name))
	if err != nil {
		return Credentials{}, err
	}
	password := string(conn.Data[kvsecret.KeyPassword])
	if password == "" {
		return Credentials{}, fmt.Errorf("%w: secret %s has no password", ErrCredentialsUnavailable, conn.Name)
	}
	return Credentials{User: kvsecret.UserName, Password: password, URI: storeOf(kv).URI(password)}, nil
}

// RotateKVCredentials replaces the password in both Secrets and then bumps
// spec.credentialsGeneration, which makes the Orchestrator restart the Pod so it reads the new ACL
// file. The store's contents are lost with the restart. The server Secret is written first: if
// the connection Secret then fails, the running Pod and the clients still agree on the old
// password, and calling Rotate again finishes the job. A stopped store is rotated too; it starts
// with the new password.
func (s *Service) RotateKVCredentials(ctx context.Context, projectID, environmentID, kvID string) error {
	kv, err := s.GetKVStore(ctx, projectID, environmentID, kvID)
	if err != nil {
		return err
	}
	if kv.DeletionTimestamp != nil {
		return ErrKVStoreDeleting
	}
	current, err := s.readSecrets(ctx, kv)
	if err != nil {
		return err
	}
	password, err := kvsecret.NewPassword()
	if err != nil {
		return fmt.Errorf("kv: %w", err)
	}
	next := kvsecret.Rotate(storeOf(kv), kvsecret.Material{Conn: current.conn.Data, Server: current.server.Data}, password)
	current.server.Data, current.conn.Data = next.Server, next.Conn
	// Once one Secret is rewritten the rest has to follow, or the Pod and its
	// clients disagree until the next rotation.
	ctx, cancel := finishing(ctx)
	defer cancel()
	for _, secret := range []*corev1.Secret{current.server, current.conn} {
		if err := s.client.Update(ctx, secret); err != nil {
			if apierrors.IsConflict(err) {
				return ErrConflict
			}
			return fmt.Errorf("kv: update secret %s: %w", secret.Name, err)
		}
	}
	return s.bumpCredentialsGeneration(ctx, projectID, environmentID, kvID)
}

// ReferencingConfigRevisions names the ConfigRevisions of the Environment whose kv_refs point at
// kvID, in name order. It does not need the KVStore to exist, so it also serves the warning
// after DeleteKVStore.
func (s *Service) ReferencingConfigRevisions(ctx context.Context, projectID, environmentID, kvID string) ([]string, error) {
	if err := validateScope(projectID, environmentID); err != nil {
		return nil, err
	}
	if err := validateKVID(kvID); err != nil {
		return nil, err
	}
	if err := s.requireOwnedEnvironment(ctx, projectID, environmentID); err != nil {
		return nil, err
	}
	var revisions paasv1beta1.ConfigRevisionList
	if err := s.client.List(ctx, &revisions, client.InNamespace(paasv1beta1.NamespaceName(environmentID))); err != nil {
		return nil, fmt.Errorf("kv: list config revisions: %w", err)
	}
	var names []string
	for i := range revisions.Items {
		if slices.ContainsFunc(revisions.Items[i].Spec.KVRefs, func(r paasv1beta1.KVRef) bool { return r.KVID == kvID }) {
			names = append(names, revisions.Items[i].Name)
		}
	}
	slices.Sort(names)
	return names, nil
}

// bumpCredentialsGeneration reads and writes the KVStore again on a conflict: the Orchestrator
// writes the same object.
func (s *Service) bumpCredentialsGeneration(ctx context.Context, projectID, environmentID, kvID string) error {
	return retry.OnError(retry.DefaultBackoff, worthRetrying, func() error {
		kv, err := s.GetKVStore(ctx, projectID, environmentID, kvID)
		if err != nil {
			return err
		}
		if kv.DeletionTimestamp != nil {
			return ErrKVStoreDeleting
		}
		kv.Spec.CredentialsGeneration++
		_, err = s.write(ctx, kv)
		return err
	})
}

func (s *Service) readSecrets(ctx context.Context, kv *paasv1beta1.KVStore) (secrets, error) {
	conn, err := s.readSecret(ctx, kv.Namespace, kvsecret.ConnSecretName(kv.Name))
	if err != nil {
		return secrets{}, err
	}
	server, err := s.readSecret(ctx, kv.Namespace, kvsecret.ServerSecretName(kv.Name))
	if err != nil {
		return secrets{}, err
	}
	return secrets{conn: conn, server: server}, nil
}

// readSecret returns one of the KVStore's Secrets, or ErrCredentialsUnavailable while it does not exist.
func (s *Service) readSecret(ctx context.Context, namespace, name string) (*corev1.Secret, error) {
	var secret corev1.Secret
	err := s.client.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, &secret)
	if apierrors.IsNotFound(err) {
		return nil, fmt.Errorf("%w: secret %s does not exist", ErrCredentialsUnavailable, name)
	}
	if err != nil {
		return nil, fmt.Errorf("kv: read secret %s: %w", name, err)
	}
	return &secret, nil
}

func storeOf(kv *paasv1beta1.KVStore) kvsecret.Store {
	return kvsecret.Store{ID: kv.Name, Name: kv.Spec.Name, Namespace: kv.Namespace}
}

// worthRetrying reports a failed write that may succeed if made again. Bumping
// the generation twice only restarts the Pod once more.
func worthRetrying(err error) bool {
	return errors.Is(err, ErrConflict) || apierrors.IsServerTimeout(err) || apierrors.IsTimeout(err) ||
		apierrors.IsServiceUnavailable(err) || apierrors.IsTooManyRequests(err) || apierrors.IsInternalError(err)
}
