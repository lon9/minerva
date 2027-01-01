package storage

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Small objects read and written through StorageService (ADR-0167), for
// clients that cannot run an S3 client. Everything else uses the S3 API with
// GetStorageCredentials (ADR-0101).
const (
	// MaxObjectBytes bounds an object's content in both directions.
	MaxObjectBytes = 256 << 10

	// ObjectCredentialLifetime is how long the credentials of one object call
	// live: the shortest STS allows.
	ObjectCredentialLifetime = 15 * time.Minute

	maxObjectKeyBytes     = 1024
	defaultObjectPageSize = 100
	maxObjectPageSize     = 1000
)

var (
	ErrObjectNotFound         = errors.New("storage: object not found")
	ErrObjectTooLarge         = errors.New("storage: the object is larger than 256 KiB; read it through the S3 API with get_storage_credentials")
	ErrObjectStoreUnavailable = errors.New("storage: the object store is unavailable")
)

// ObjectInfo describes one object.
type ObjectInfo struct {
	Key        string
	Size       int64
	UpdateTime time.Time
}

// Object is an object with its content.
type Object struct {
	ObjectInfo
	ContentType string
	Content     []byte
}

// ObjectStore reads and writes the objects of the bucket creds is limited to,
// with those credentials and no others: the session policy stays the tenant
// isolation boundary (ADR-0066).
type ObjectStore interface {
	PutObject(ctx context.Context, creds Credentials, key, contentType string, content []byte) error
	// GetObject returns ErrObjectNotFound for a missing key and
	// ErrObjectTooLarge for one over maxBytes.
	GetObject(ctx context.Context, creds Credentials, key string, maxBytes int64) (Object, error)
	ListObjects(ctx context.Context, creds Credentials, prefix, pageToken string, limit int) ([]ObjectInfo, string, error)
}

// PutObject writes content under key in one live bucket of the project.
func (s *Service) PutObject(ctx context.Context, projectID, bucketName, key, contentType string, content []byte) (ObjectInfo, error) {
	if err := validateObjectKey(key); err != nil {
		return ObjectInfo{}, err
	}
	if len(content) > MaxObjectBytes {
		return ObjectInfo{}, invalidArgument("content is %d bytes, more than the limit of %d", len(content), MaxObjectBytes)
	}
	store, creds, err := s.objectStore(ctx, projectID, bucketName, DataAccessWrite)
	if err != nil {
		return ObjectInfo{}, err
	}
	if err := store.PutObject(ctx, creds, key, contentType, content); err != nil {
		return ObjectInfo{}, objectStoreError(err)
	}
	return ObjectInfo{Key: key, Size: int64(len(content)), UpdateTime: s.now()}, nil
}

// GetObject reads the object under key.
func (s *Service) GetObject(ctx context.Context, projectID, bucketName, key string) (Object, error) {
	if err := validateObjectKey(key); err != nil {
		return Object{}, err
	}
	store, creds, err := s.objectStore(ctx, projectID, bucketName, DataAccessRead)
	if err != nil {
		return Object{}, err
	}
	object, err := store.GetObject(ctx, creds, key, MaxObjectBytes)
	if err != nil {
		return Object{}, objectStoreError(err)
	}
	return object, nil
}

// ListObjects lists the bucket's objects in key order.
func (s *Service) ListObjects(ctx context.Context, projectID, bucketName, prefix, pageToken string, pageSize int) ([]ObjectInfo, string, error) {
	if err := validateObjectPrefix(prefix); err != nil {
		return nil, "", err
	}
	if pageSize <= 0 {
		pageSize = defaultObjectPageSize
	}
	store, creds, err := s.objectStore(ctx, projectID, bucketName, DataAccessRead)
	if err != nil {
		return nil, "", err
	}
	objects, next, err := store.ListObjects(ctx, creds, prefix, pageToken, min(pageSize, maxObjectPageSize))
	if err != nil {
		return nil, "", objectStoreError(err)
	}
	return objects, next, nil
}

// objectStore resolves the bucket and returns its cell's store with
// credentials for that bucket and access alone.
func (s *Service) objectStore(ctx context.Context, projectID, bucketName string, access DataAccess) (ObjectStore, Credentials, error) {
	creds, cell, err := s.bucketCredentials(ctx, projectID, bucketName, []DataAccess{access}, ObjectCredentialLifetime)
	if errors.Is(err, ErrCredentialsUnavailable) {
		return nil, Credentials{}, fmt.Errorf("%w: %w", ErrObjectStoreUnavailable, err)
	}
	if err != nil {
		return nil, Credentials{}, err
	}
	if cell.Objects == nil {
		return nil, Credentials{}, ErrObjectStoreUnavailable
	}
	return cell.Objects, creds, nil
}

func objectStoreError(err error) error {
	if errors.Is(err, ErrObjectNotFound) || errors.Is(err, ErrObjectTooLarge) {
		return err
	}
	return fmt.Errorf("%w: %w", ErrObjectStoreUnavailable, err)
}

// validateObjectKey accepts a slash-separated key. SeaweedFS stores keys as
// filer paths, so empty, "." and ".." segments are refused.
func validateObjectKey(key string) error {
	if key == "" {
		return invalidArgument("key is required")
	}
	if err := validateKeyPath(key, "key", false); err != nil {
		return err
	}
	segments := strings.Split(key, "/")
	for _, directory := range segments[:len(segments)-1] {
		// SeaweedFS keeps multipart uploads and object versions in directories
		// of these names: a key under one can be read but is never listed.
		if directory == ".uploads" || strings.HasSuffix(directory, ".versions") {
			return invalidArgument("key must not have a directory named \".uploads\" or ending in \".versions\"")
		}
	}
	return nil
}

// validateObjectPrefix is validateObjectKey for the start of a key, which may
// be empty, end in "/" or stop in the middle of a segment.
func validateObjectPrefix(prefix string) error {
	if prefix == "" {
		return nil
	}
	return validateKeyPath(prefix, "prefix", true)
}

func validateKeyPath(path, what string, isPrefix bool) error {
	if len(path) > maxObjectKeyBytes {
		return invalidArgument("%s is longer than %d bytes", what, maxObjectKeyBytes)
	}
	if !utf8.ValidString(path) || strings.ContainsFunc(path, unicode.IsControl) {
		return invalidArgument("%s must be UTF-8 without control characters", what)
	}
	segments := strings.Split(path, "/")
	for i, segment := range segments {
		// A prefix may end in "/" or in the first characters of a segment.
		last := isPrefix && i == len(segments)-1
		if last && i > 0 && segment == "" {
			continue
		}
		if segment == "" || segment == ".." || (segment == "." && !last) {
			return invalidArgument("%s must not start or end with \"/\" or contain an empty, \".\" or \"..\" segment", what)
		}
	}
	return nil
}
