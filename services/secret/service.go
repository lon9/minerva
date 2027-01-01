package secret

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/lon9/minerva/db/secretrepo"
	"github.com/lon9/minerva/pkg/apipage"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/fieldmask"
	"github.com/lon9/minerva/pkg/managedlabel"
	"github.com/lon9/minerva/pkg/pagetoken"
	"github.com/lon9/minerva/pkg/resname"
	"github.com/lon9/minerva/pkg/secretbox"
	"github.com/lon9/minerva/pkg/workloadid"
	secretv1 "github.com/lon9/minerva/proto/paas/secret/v1"
)

const (
	defaultPageSize     = 50
	maxPageSize         = 200
	maxDescriptionBytes = 1024
	// projectDeleteBatch bounds one DELETE statement of a Project deletion.
	projectDeleteBatch = 100
)

var (
	// ErrInvalidArgument marks a request that can never succeed.
	ErrInvalidArgument = errors.New("invalid argument")
	// ErrVersionNotEnabled refuses reading a disabled or destroyed version.
	ErrVersionNotEnabled = errors.New("the secret version is not enabled")
	// ErrVersionDestroyed refuses enabling or disabling a destroyed version.
	ErrVersionDestroyed = errors.New("the secret version is destroyed")
	// errUnreadable is a stored value that no loaded key opens.
	errUnreadable = errors.New("stored value cannot be decrypted")
)

func invalidArgument(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrInvalidArgument}, args...)...)
}

// Store is the persistence Service needs; *secretrepo.Repository implements it.
type Store interface {
	Create(ctx context.Context, in secretrepo.NewSecret, limit int) (secretrepo.Secret, error)
	Get(ctx context.Context, projectID, secretID string) (secretrepo.Secret, error)
	List(ctx context.Context, p secretrepo.ListParams) ([]secretrepo.Secret, error)
	Update(ctx context.Context, projectID, secretID string, u secretrepo.Update) (secretrepo.Secret, error)
	SoftDelete(ctx context.Context, projectID, secretID string) (secretrepo.Secret, error)
	Restore(ctx context.Context, projectID, secretID string, grace time.Duration) (secretrepo.Secret, error)
	AddVersion(ctx context.Context, projectID, secretID string, limit int, seal secretrepo.SealFunc) (secretrepo.Version, error)
	ListVersions(ctx context.Context, projectID, secretID string, beforeVersion int32, limit int) ([]secretrepo.Version, error)
	UpdateVersionState(ctx context.Context, projectID, secretID string, version int32, decide func(string) (string, error)) (secretrepo.Version, error)
	GetForAccess(ctx context.Context, projectID, name string, version int32) (secretrepo.SealedVersion, error)
	DeleteProjectBatch(ctx context.Context, projectID string, limit int) (int, error)
	ListByTask(ctx context.Context, projectID, taskID string) ([]secretrepo.Secret, error)
}

var _ Store = (*secretrepo.Repository)(nil)

// Keys seals and opens values; *secretbox.Keyring implements it.
type Keys interface {
	Seal(plaintext, aad []byte) (secretbox.Sealed, error)
	Open(s secretbox.Sealed, aad []byte) ([]byte, error)
}

// Limits are the design doc 3 limits.
type Limits struct {
	MaxSecretsPerProject int
	MaxVersionsPerSecret int
	MaxValueBytes        int
	DeleteGrace          time.Duration
}

// DefaultLimits are the values of design doc 3.
var DefaultLimits = Limits{MaxSecretsPerProject: 1000, MaxVersionsPerSecret: 100, MaxValueBytes: 64 << 10, DeleteGrace: 7 * 24 * time.Hour}

// Service is Secret Service's business logic. It does no authorisation: the
// Server checks permissions before calling it.
type Service struct {
	store  Store
	keys   Keys
	limits Limits
}

// NewService wires a Service.
func NewService(store Store, keys Keys, limits Limits) *Service {
	return &Service{store: store, keys: keys, limits: limits}
}

// canonicalProject returns the one spelling of a project id. It is part of every
// value's AAD and what Project deletion matches on.
func canonicalProject(projectID string) (string, error) {
	id, err := uuid.Parse(projectID)
	if err != nil {
		return "", invalidArgument("project_id must be a UUID")
	}
	return id.String(), nil
}

// ids validates the pair every per-secret operation takes. A malformed secret_id
// names no secret, so it is not found rather than invalid.
func ids(projectID, secretID string) (string, error) {
	project, err := canonicalProject(projectID)
	if err != nil {
		return "", err
	}
	if !workloadid.Valid(workloadid.Secret, secretID) {
		return "", secretrepo.ErrNotFound
	}
	return project, nil
}

func validateDescription(d string) error {
	if len(d) > maxDescriptionBytes {
		return invalidArgument("description must be at most %d bytes", maxDescriptionBytes)
	}
	if strings.ContainsRune(d, 0) {
		return invalidArgument("description must not contain NUL")
	}
	return nil
}

func validateLabels(labels map[string]string) error {
	if err := managedlabel.Validate(labels); err != nil {
		return invalidArgument("%v", err)
	}
	return nil
}

// Create makes an empty secret.
func (s *Service) Create(ctx context.Context, projectID, name, description string, labels map[string]string, taskID string) (secretrepo.Secret, error) {
	project, err := canonicalProject(projectID)
	if err != nil {
		return secretrepo.Secret{}, err
	}
	if err := resname.Validate(name); err != nil {
		return secretrepo.Secret{}, invalidArgument("%v", err)
	}
	if err := validateDescription(description); err != nil {
		return secretrepo.Secret{}, err
	}
	if err := validateLabels(labels); err != nil {
		return secretrepo.Secret{}, err
	}
	return s.store.Create(ctx, secretrepo.NewSecret{
		TaskID: taskID,
		ID:     workloadid.New(workloadid.Secret), ProjectID: project, Name: name, Description: description, Labels: labels,
	}, s.limits.MaxSecretsPerProject)
}

// Get returns a secret's metadata, deleted or not.
func (s *Service) Get(ctx context.Context, projectID, secretID string) (secretrepo.Secret, error) {
	project, err := ids(projectID, secretID)
	if err != nil {
		return secretrepo.Secret{}, err
	}
	return s.store.Get(ctx, project, secretID)
}

// List returns one page of a Project's secrets and the next page's token.
func (s *Service) List(ctx context.Context, req *secretv1.ListSecretsRequest) ([]secretrepo.Secret, string, error) {
	project, err := canonicalProject(req.GetProjectId())
	if err != nil {
		return nil, "", err
	}
	if req.GetName() != "" && resname.Validate(req.GetName()) != nil {
		return nil, "", invalidArgument("%v", resname.ErrInvalid)
	}
	after, err := pagetoken.DecodeName(req.GetPageToken())
	if err != nil || (after != "" && !workloadid.Valid(workloadid.Secret, after)) {
		return nil, "", invalidArgument("%v", pagetoken.ErrInvalid)
	}
	size := apipage.Clamp(int(req.GetPageSize()), defaultPageSize, maxPageSize)
	// One extra row says whether there is another page.
	out, err := s.store.List(ctx, secretrepo.ListParams{
		ProjectID: project, Name: req.GetName(), ShowDeleted: req.GetShowDeleted(), AfterID: after, Limit: size + 1,
	})
	if err != nil {
		return nil, "", err
	}
	if len(out) <= size {
		return out, "", nil
	}
	return out[:size], pagetoken.EncodeName(out[size-1].ID), nil
}

// Update changes the description and labels named by the mask. It returns the
// changed paths with the secret.
func (s *Service) Update(ctx context.Context, projectID, secretID string, resource *secretv1.Secret, mask *fieldmaskpb.FieldMask) (secretrepo.Secret, []string, error) {
	project, err := ids(projectID, secretID)
	if err != nil {
		return secretrepo.Secret{}, nil, err
	}
	if resource == nil {
		resource = &secretv1.Secret{}
	}
	paths, err := fieldmask.Resolve(resource, mask)
	if err != nil {
		return secretrepo.Secret{}, nil, invalidArgument("%v", err)
	}
	var u secretrepo.Update
	for _, path := range paths {
		switch path {
		case "description":
			d := resource.GetDescription()
			if err := validateDescription(d); err != nil {
				return secretrepo.Secret{}, nil, err
			}
			u.Description = &d
		case "labels":
			labels := resource.GetLabels()
			if err := validateLabels(labels); err != nil {
				return secretrepo.Secret{}, nil, err
			}
			u.Labels = &labels
		case "name":
			return secretrepo.Secret{}, nil, fmt.Errorf("%w: name", fieldmask.ErrImmutable)
		default:
			return secretrepo.Secret{}, nil, invalidArgument("update_mask: %q cannot be updated (updatable: description, labels)", path)
		}
	}
	tag := resource.GetEtag()
	if tag == "" {
		return secretrepo.Secret{}, nil, etag.ErrRequired
	}
	micros, err := strconv.ParseInt(tag, 10, 64)
	if err != nil {
		return secretrepo.Secret{}, nil, etag.ErrMismatch
	}
	u.ExpectUpdateTime = time.UnixMicro(micros)
	out, err := s.store.Update(ctx, project, secretID, u)
	if errors.Is(err, secretrepo.ErrStale) {
		return secretrepo.Secret{}, nil, etag.ErrMismatch
	}
	return out, paths, err
}

// Delete soft-deletes a secret.
func (s *Service) Delete(ctx context.Context, projectID, secretID string) (secretrepo.Secret, error) {
	project, err := ids(projectID, secretID)
	if err != nil {
		return secretrepo.Secret{}, err
	}
	return s.store.SoftDelete(ctx, project, secretID)
}

// Restore undoes Delete while the secret has not been purged.
func (s *Service) Restore(ctx context.Context, projectID, secretID string) (secretrepo.Secret, error) {
	project, err := ids(projectID, secretID)
	if err != nil {
		return secretrepo.Secret{}, err
	}
	return s.store.Restore(ctx, project, secretID, s.limits.DeleteGrace)
}

// AddVersion seals value as the secret's next version.
func (s *Service) AddVersion(ctx context.Context, projectID, secretID string, value Value) (secretrepo.Version, string, error) {
	project, err := canonicalProject(projectID)
	if err != nil {
		return secretrepo.Version{}, "", err
	}
	if n := len(value.Bytes()); n == 0 || n > s.limits.MaxValueBytes {
		return secretrepo.Version{}, "", invalidArgument("data must be 1 to %d bytes", s.limits.MaxValueBytes)
	}
	if !workloadid.Valid(workloadid.Secret, secretID) {
		return secretrepo.Version{}, "", secretrepo.ErrNotFound
	}
	v, err := s.store.AddVersion(ctx, project, secretID, s.limits.MaxVersionsPerSecret, func(version int32) (secretbox.Sealed, error) {
		return s.keys.Seal(value.Bytes(), secretrepo.VersionAAD(project, secretID, version))
	})
	return v, project, err
}

// ListVersions returns one page of versions, newest first.
func (s *Service) ListVersions(ctx context.Context, projectID, secretID string, pageSize int, token string) ([]secretrepo.Version, string, string, error) {
	project, err := canonicalProject(projectID)
	if err != nil {
		return nil, "", "", err
	}
	var before int64
	raw, err := pagetoken.DecodeName(token)
	if err == nil && raw != "" {
		before, err = strconv.ParseInt(raw, 10, 32)
	}
	if err != nil || before < 0 {
		return nil, "", "", invalidArgument("%v", pagetoken.ErrInvalid)
	}
	if !workloadid.Valid(workloadid.Secret, secretID) {
		return nil, "", "", secretrepo.ErrNotFound
	}
	size := apipage.Clamp(pageSize, defaultPageSize, maxPageSize)
	out, err := s.store.ListVersions(ctx, project, secretID, int32(before), size+1)
	if err != nil {
		return nil, "", "", err
	}
	if len(out) <= size {
		return out, "", project, nil
	}
	return out[:size], pagetoken.EncodeName(strconv.Itoa(int(out[size-1].Number))), project, nil
}

// stateChange decides the next state of a version (design doc 3): ENABLED and
// DISABLED swap freely, DESTROYED is final, and repeating a change is a no-op.
func stateChange(to string) func(string) (string, error) {
	return func(current string) (string, error) {
		if current == secretrepo.StateDestroyed && to != secretrepo.StateDestroyed {
			return "", ErrVersionDestroyed
		}
		return to, nil
	}
}

// SetVersionState enables, disables or destroys a version.
func (s *Service) SetVersionState(ctx context.Context, projectID, secretID string, version int32, to string) (secretrepo.Version, string, error) {
	project, err := canonicalProject(projectID)
	if err != nil {
		return secretrepo.Version{}, "", err
	}
	if version < 1 {
		return secretrepo.Version{}, "", invalidArgument("version must be 1 or greater")
	}
	if !workloadid.Valid(workloadid.Secret, secretID) {
		return secretrepo.Version{}, "", secretrepo.ErrNotFound
	}
	v, err := s.store.UpdateVersionState(ctx, project, secretID, version, stateChange(to))
	return v, project, err
}

// Accessed is the result of reading a version.
type Accessed struct {
	ProjectID string
	SecretID  string
	Version   int32
	Value     Value
}

// Access opens the value of the named secret. Version 0 is the highest enabled
// one.
func (s *Service) Access(ctx context.Context, projectID, name string, version int32) (Accessed, error) {
	project, err := canonicalProject(projectID)
	if err != nil {
		return Accessed{}, err
	}
	if err := resname.Validate(name); err != nil {
		return Accessed{}, invalidArgument("%v", err)
	}
	if version < 0 {
		return Accessed{}, invalidArgument("version must not be negative")
	}
	stored, err := s.store.GetForAccess(ctx, project, name, version)
	if err != nil {
		return Accessed{}, err
	}
	if stored.State != secretrepo.StateEnabled {
		return Accessed{}, ErrVersionNotEnabled
	}
	plain, err := s.keys.Open(stored.Sealed, secretrepo.VersionAAD(project, stored.SecretID, stored.Number))
	if err != nil {
		return Accessed{}, fmt.Errorf("%w: secret %s version %d: %w", errUnreadable, stored.SecretID, stored.Number, err)
	}
	return Accessed{ProjectID: project, SecretID: stored.SecretID, Version: stored.Number, Value: NewValue(plain)}, nil
}

// DeleteProject removes every secret of a Project at once, with no grace period
// (ADR-0153 Decision 9). It is idempotent.
func (s *Service) DeleteProject(ctx context.Context, projectID string) error {
	project, err := canonicalProject(projectID)
	if err != nil {
		return err
	}
	for {
		n, err := s.store.DeleteProjectBatch(ctx, project, projectDeleteBatch)
		if err != nil {
			return err
		}
		if n == 0 {
			return nil
		}
	}
}
