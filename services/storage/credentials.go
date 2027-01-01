package storage

import (
	"context"
	"fmt"
	"time"
)

// CredentialLifetime is how long issued STS credentials stay valid.
const CredentialLifetime = time.Hour

// Credentials is a temporary S3 credential set in AWS STS form.
type Credentials struct {
	AccessKeyID     string
	SecretAccessKey string
	SessionToken    string
	Expiration      time.Time
	// PhysicalBucket is the SeaweedFS bucket the credentials are limited to.
	PhysicalBucket string
	// S3Endpoint is the public S3 URL of the cell holding the bucket; tenants
	// connect there (ADR-0148). Empty when the cell has none configured.
	S3Endpoint string
}

// CredentialIssuer assumes a role in SeaweedFS's STS with the Storage Service's
// own credentials and narrows it with an inline session policy (ADR-0066).
type CredentialIssuer interface {
	AssumeRole(ctx context.Context, sessionPolicy string, lifetime time.Duration) (Credentials, error)
}

// WithCells enables GetStorageCredentials: credentials are issued by the STS
// of the cell the bucket lives in.
func WithCells(cells CellResolver) ServiceOption {
	return func(s *Service) { s.cells = cells }
}

// GetStorageCredentials issues temporary credentials limited to one live,
// provisioned bucket of the project and the requested accesses. The caller
// must already have been authorised for every requested access.
func (s *Service) GetStorageCredentials(ctx context.Context, projectID, bucketName string, accesses []DataAccess) (Credentials, error) {
	creds, _, err := s.bucketCredentials(ctx, projectID, bucketName, accesses, CredentialLifetime)
	return creds, err
}

// bucketCredentials is GetStorageCredentials, also returning the bucket's cell.
func (s *Service) bucketCredentials(ctx context.Context, projectID, bucketName string, accesses []DataAccess, lifetime time.Duration) (Credentials, CellClient, error) {
	if s.cells == nil {
		return Credentials{}, CellClient{}, ErrCredentialsUnavailable
	}
	b, err := s.GetBucket(ctx, projectID, bucketName)
	if err != nil {
		return Credentials{}, CellClient{}, err
	}
	if b.DeletionTimestamp != nil || b.Spec.DeletionRequestedAt != nil {
		return Credentials{}, CellClient{}, ErrBucketNotFound
	}
	if b.Status.PhysicalName == "" {
		return Credentials{}, CellClient{}, ErrBucketNotReady
	}
	policy, err := SessionPolicy(b.Status.PhysicalName, accesses)
	if err != nil {
		return Credentials{}, CellClient{}, err
	}
	cell, err := s.cells.Get(ctx, b.Status.Cell)
	if err != nil {
		return Credentials{}, CellClient{}, fmt.Errorf("%w: %v", ErrCredentialsUnavailable, err)
	}
	if cell.Issuer == nil {
		return Credentials{}, CellClient{}, ErrCredentialsUnavailable
	}
	creds, err := cell.Issuer.AssumeRole(ctx, policy, lifetime)
	if err != nil {
		return Credentials{}, CellClient{}, fmt.Errorf("%w: %v", ErrCredentialsUnavailable, err)
	}
	creds.PhysicalBucket = b.Status.PhysicalName
	creds.S3Endpoint = cell.PublicS3Endpoint
	return creds, cell, nil
}
