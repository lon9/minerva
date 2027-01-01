// Package manifestrepo implements the Postgres repository of the manifest
// service's schema (db/manifest/migrations): templates, their versions and
// their publications.
//
// A template belongs to a Project, or to the Platform (a common template, whose
// project_id is NULL). Changes take the Project id, or are the *Common methods,
// so neither can reach the other's templates. Reads take the reading Project and
// its Organization, and also see common templates and published versions.
package manifestrepo

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrNotFound         = errors.New("manifestrepo: not found")
	ErrNameTaken        = errors.New("manifestrepo: name is already taken")
	ErrTooManyTemplates = errors.New("manifestrepo: too many templates in the project")
	ErrTooManyVersions  = errors.New("manifestrepo: too many versions of the template")
	// ErrProjectDeleted is returned when Create targets a Project whose
	// templates have been removed by its deletion.
	ErrProjectDeleted = errors.New("manifestrepo: the project is being deleted")
	// ErrProjectFull: the Project's stored versions would exceed their size.
	ErrProjectFull = errors.New("manifestrepo: the project's templates are too large")
	// errNoProject guards a Project operation from reaching the common templates.
	errNoProject = errors.New("manifestrepo: no project")
)

// Template is one templates row. ProjectID is "" for a common template.
type Template struct {
	ID            string
	ProjectID     string
	Name          string
	Description   string
	LatestVersion int32
	CreatedBy     string
	CreateTime    time.Time
	UpdateTime    time.Time
	// PublishedVersion is the version published to PublishedOrganizationID;
	// 0 and "" when there is none.
	PublishedVersion        int32
	PublishedOrganizationID string
}

// Publication makes one version of a Project's template readable by the
// Projects of an Organization.
type Publication struct {
	ProjectID      string
	TemplateID     string
	OrganizationID string
	Version        int32
	PublishedBy    string
}

// VersionContent is what one immutable version holds. Parameters is JSON.
type VersionContent struct {
	Parameters []byte
	Manifest   string
}

// Version is one template_versions row.
type Version struct {
	TemplateID string
	Number     int32
	VersionContent
	CreatedBy  string
	CreateTime time.Time
}

// NewTemplate is what Create inserts, with its first version.
type NewTemplate struct {
	ID, ProjectID, Name, Description, CreatedBy string
	Version                                     VersionContent
}

// Repository reads and writes the manifest service's tables.
type Repository struct {
	db              *pgxpool.Pool
	maxProjectBytes int64
}

// defaultMaxProjectBytes bounds what one Project's versions take, and what the
// common templates take: without it the limits on their number would allow
// gigabytes on a database others share.
const defaultMaxProjectBytes = 16 << 20

// Option configures a Repository.
type Option func(*Repository)

// WithMaxProjectBytes overrides the size one Project's versions may take.
func WithMaxProjectBytes(n int64) Option { return func(r *Repository) { r.maxProjectBytes = n } }

// New returns a repository backed by db.
func New(db *pgxpool.Pool, opts ...Option) *Repository {
	r := &Repository{db: db, maxProjectBytes: defaultMaxProjectBytes}
	for _, opt := range opts {
		opt(r)
	}
	return r
}

const selectTemplates = `SELECT t.template_id, COALESCE(t.project_id::text, ''), t.name, t.description, t.latest_version,
	t.created_by, t.create_time, t.update_time, COALESCE(p.version, 0), COALESCE(p.organization_id::text, '')
	FROM templates t LEFT JOIN template_publications p USING (template_id) `

// visible is what a Project ($1) of an Organization ($2, "" for none) reads.
const visible = `(t.project_id = $1::uuid OR t.project_id IS NULL OR p.organization_id = NULLIF($2::text, '')::uuid)`

func scanTemplate(row pgx.Row) (Template, error) {
	var t Template
	err := row.Scan(&t.ID, &t.ProjectID, &t.Name, &t.Description, &t.LatestVersion, &t.CreatedBy, &t.CreateTime, &t.UpdateTime,
		&t.PublishedVersion, &t.PublishedOrganizationID)
	return t, err
}

func notFoundOr(err error, what string) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return fmt.Errorf("manifestrepo: %s: %w", what, err)
}

// inTx runs fn in a transaction that is serialised with every other writer of
// the Project, or of the common templates when projectID is "", committing only
// when fn returns nil.
func (r *Repository) inTx(ctx context.Context, projectID, what string, fn func(tx pgx.Tx) error) error {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("manifestrepo: %s: begin: %w", what, err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('manifest:' || COALESCE(NULLIF($1::text, '')::uuid::text, 'common'), 0))`, projectID); err != nil {
		return fmt.Errorf("manifestrepo: %s: lock project: %w", what, err)
	}
	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("manifestrepo: %s: commit: %w", what, err)
	}
	return nil
}

func insertVersion(ctx context.Context, tx pgx.Tx, templateID string, number int32, createdBy string, c VersionContent) (Version, error) {
	v := Version{TemplateID: templateID, Number: number, VersionContent: c, CreatedBy: createdBy}
	err := tx.QueryRow(ctx, `INSERT INTO template_versions (template_id, version, parameters, manifest, created_by)
		VALUES ($1, $2, $3, $4, $5) RETURNING create_time`, templateID, number, c.Parameters, c.Manifest, createdBy).Scan(&v.CreateTime)
	if err != nil {
		return Version{}, fmt.Errorf("manifestrepo: insert version: %w", err)
	}
	return v, nil
}

// checkRoom refuses a version that would take the scope over its size.
func (r *Repository) checkRoom(ctx context.Context, tx pgx.Tx, projectID string, c VersionContent) error {
	var used int64
	if err := tx.QueryRow(ctx, `SELECT COALESCE(sum(octet_length(v.manifest) + octet_length(v.parameters::text)), 0)
		FROM template_versions v JOIN templates t USING (template_id)
		WHERE t.project_id IS NOT DISTINCT FROM NULLIF($1::text, '')::uuid`, projectID).Scan(&used); err != nil {
		return fmt.Errorf("manifestrepo: measure templates: %w", err)
	}
	if used+int64(len(c.Manifest))+int64(len(c.Parameters)) > r.maxProjectBytes {
		return ErrProjectFull
	}
	return nil
}

// Create inserts a template with version 1, unless the Project already holds
// limit of them.
func (r *Repository) Create(ctx context.Context, in NewTemplate, limit int) (Template, error) {
	if in.ProjectID == "" {
		return Template{}, errNoProject
	}
	return r.create(ctx, in, limit)
}

// CreateCommon is Create for a common template; in.ProjectID is ignored.
func (r *Repository) CreateCommon(ctx context.Context, in NewTemplate, limit int) (Template, error) {
	in.ProjectID = ""
	return r.create(ctx, in, limit)
}

func (r *Repository) create(ctx context.Context, in NewTemplate, limit int) (Template, error) {
	var out Template
	err := r.inTx(ctx, in.ProjectID, "create template", func(tx pgx.Tx) error {
		var gone, taken bool
		var count int
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM deleted_projects WHERE project_id = NULLIF($1::text, '')::uuid),
			count(*), COALESCE(bool_or(name = $2), false) FROM templates
			WHERE project_id IS NOT DISTINCT FROM NULLIF($1::text, '')::uuid`,
			in.ProjectID, in.Name).Scan(&gone, &count, &taken); err != nil {
			return fmt.Errorf("manifestrepo: check project: %w", err)
		}
		// The name is checked before the limit: it is the more useful answer.
		switch {
		case gone:
			return ErrProjectDeleted
		case taken:
			return ErrNameTaken
		case count >= limit:
			return ErrTooManyTemplates
		}
		if err := r.checkRoom(ctx, tx, in.ProjectID, in.Version); err != nil {
			return err
		}
		out = Template{ID: in.ID, ProjectID: in.ProjectID, Name: in.Name, Description: in.Description, LatestVersion: 1, CreatedBy: in.CreatedBy}
		if err := tx.QueryRow(ctx, `INSERT INTO templates (template_id, project_id, name, description, latest_version, created_by)
			VALUES ($1, NULLIF($2::text, '')::uuid, $3, $4, 1, $5) RETURNING create_time, update_time`,
			in.ID, in.ProjectID, in.Name, in.Description, in.CreatedBy).Scan(&out.CreateTime, &out.UpdateTime); err != nil {
			return fmt.Errorf("manifestrepo: insert template: %w", err)
		}
		_, err := insertVersion(ctx, tx, in.ID, 1, in.CreatedBy, in.Version)
		return err
	})
	if err != nil {
		return Template{}, err
	}
	return out, nil
}

// AddVersion adds the next version, unless the template already has limit.
func (r *Repository) AddVersion(ctx context.Context, projectID, templateID, createdBy string, c VersionContent, limit int) (Version, error) {
	if projectID == "" {
		return Version{}, errNoProject
	}
	return r.addVersion(ctx, projectID, templateID, createdBy, c, limit)
}

// AddCommonVersion is AddVersion for a common template.
func (r *Repository) AddCommonVersion(ctx context.Context, templateID, createdBy string, c VersionContent, limit int) (Version, error) {
	return r.addVersion(ctx, "", templateID, createdBy, c, limit)
}

func (r *Repository) addVersion(ctx context.Context, projectID, templateID, createdBy string, c VersionContent, limit int) (Version, error) {
	var out Version
	err := r.inTx(ctx, projectID, "add version", func(tx pgx.Tx) error {
		var latest int32
		if err := tx.QueryRow(ctx, `SELECT latest_version FROM templates
			WHERE project_id IS NOT DISTINCT FROM NULLIF($1::text, '')::uuid AND template_id = $2`,
			projectID, templateID).Scan(&latest); err != nil {
			return notFoundOr(err, "read template")
		}
		if int(latest) >= limit {
			return ErrTooManyVersions
		}
		if err := r.checkRoom(ctx, tx, projectID, c); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE templates SET latest_version = $2, update_time = now() WHERE template_id = $1`,
			templateID, latest+1); err != nil {
			return fmt.Errorf("manifestrepo: update template: %w", err)
		}
		var err error
		out, err = insertVersion(ctx, tx, templateID, latest+1, createdBy, c)
		return err
	})
	if err != nil {
		return Version{}, err
	}
	return out, nil
}

// GetVisible returns one template the Project can read.
func (r *Repository) GetVisible(ctx context.Context, projectID, organizationID, templateID string) (Template, error) {
	t, err := scanTemplate(r.db.QueryRow(ctx, selectTemplates+`WHERE `+visible+` AND t.template_id = $3`,
		projectID, organizationID, templateID))
	if err != nil {
		return Template{}, notFoundOr(err, "get template")
	}
	return t, nil
}

// GetCommon returns one common template.
func (r *Repository) GetCommon(ctx context.Context, templateID string) (Template, error) {
	t, err := scanTemplate(r.db.QueryRow(ctx, selectTemplates+`WHERE t.project_id IS NULL AND t.template_id = $1`, templateID))
	if err != nil {
		return Template{}, notFoundOr(err, "get common template")
	}
	return t, nil
}

// GetVisibleVersion returns one version the Project can read: any of its own
// and of a common template, and only the published one of another Project's.
// Number 0 is the latest of those.
func (r *Repository) GetVisibleVersion(ctx context.Context, projectID, organizationID, templateID string, number int32) (Version, error) {
	const own = `(t.project_id = $1::uuid OR t.project_id IS NULL)`
	return r.version(ctx, templateID, `FROM template_versions v JOIN templates t USING (template_id)
		LEFT JOIN template_publications p USING (template_id)
		WHERE `+visible+` AND t.template_id = $3
		AND (`+own+` OR v.version = p.version)
		AND v.version = CASE WHEN $4::int <> 0 THEN $4::int WHEN `+own+` THEN t.latest_version ELSE p.version END`,
		projectID, organizationID, templateID, number)
}

// GetCommonVersion returns one version of a common template; number 0 is the
// latest.
func (r *Repository) GetCommonVersion(ctx context.Context, templateID string, number int32) (Version, error) {
	return r.version(ctx, templateID, `FROM template_versions v JOIN templates t USING (template_id)
		WHERE t.project_id IS NULL AND t.template_id = $1
		AND v.version = CASE WHEN $2::int = 0 THEN t.latest_version ELSE $2::int END`, templateID, number)
}

func (r *Repository) version(ctx context.Context, templateID, from string, args ...any) (Version, error) {
	v := Version{TemplateID: templateID}
	err := r.db.QueryRow(ctx, `SELECT v.version, v.parameters, v.manifest, v.created_by, v.create_time `+from, args...).
		Scan(&v.Number, &v.Parameters, &v.Manifest, &v.CreatedBy, &v.CreateTime)
	if err != nil {
		return Version{}, notFoundOr(err, "get version")
	}
	return v, nil
}

// ListVisible returns up to limit templates the Project can read after afterID,
// by id.
func (r *Repository) ListVisible(ctx context.Context, projectID, organizationID, afterID string, limit int) ([]Template, error) {
	return r.list(ctx, selectTemplates+`WHERE `+visible+` AND t.template_id > $3 ORDER BY t.template_id LIMIT $4`,
		projectID, organizationID, afterID, limit)
}

// ListCommon is ListVisible for the common templates alone.
func (r *Repository) ListCommon(ctx context.Context, afterID string, limit int) ([]Template, error) {
	return r.list(ctx, selectTemplates+`WHERE t.project_id IS NULL AND t.template_id > $1 ORDER BY t.template_id LIMIT $2`,
		afterID, limit)
}

func (r *Repository) list(ctx context.Context, query string, args ...any) ([]Template, error) {
	rows, err := r.db.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("manifestrepo: list templates: %w", err)
	}
	defer rows.Close()
	var out []Template
	for rows.Next() {
		t, err := scanTemplate(rows)
		if err != nil {
			return nil, fmt.Errorf("manifestrepo: scan template: %w", err)
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("manifestrepo: list templates: %w", err)
	}
	return out, nil
}

// Publish publishes a version of the Project's template, replacing what was
// published of it before.
func (r *Repository) Publish(ctx context.Context, p Publication) error {
	if p.ProjectID == "" {
		return errNoProject
	}
	return r.inTx(ctx, p.ProjectID, "publish template", func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `INSERT INTO template_publications (template_id, organization_id, version, published_by)
			SELECT t.template_id, $3::uuid, v.version, $5 FROM templates t JOIN template_versions v USING (template_id)
			WHERE t.project_id = $1::uuid AND t.template_id = $2 AND v.version = $4
			ON CONFLICT (template_id) DO UPDATE SET organization_id = EXCLUDED.organization_id, version = EXCLUDED.version,
				published_by = EXCLUDED.published_by, publish_time = now()`,
			p.ProjectID, p.TemplateID, p.OrganizationID, p.Version, p.PublishedBy)
		if err != nil {
			return fmt.Errorf("manifestrepo: publish: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// Unpublish withdraws the publication of the Project's template.
func (r *Repository) Unpublish(ctx context.Context, projectID, templateID string) error {
	if projectID == "" {
		return errNoProject
	}
	return r.inTx(ctx, projectID, "unpublish template", func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM template_publications p USING templates t
			WHERE p.template_id = t.template_id AND t.project_id = $1::uuid AND t.template_id = $2`, projectID, templateID)
		if err != nil {
			return fmt.Errorf("manifestrepo: unpublish: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// Delete removes a template of the Project and its versions.
func (r *Repository) Delete(ctx context.Context, projectID, templateID string) error {
	if projectID == "" {
		return errNoProject
	}
	return r.delete(ctx, projectID, templateID)
}

// DeleteCommon removes a common template and its versions.
func (r *Repository) DeleteCommon(ctx context.Context, templateID string) error {
	return r.delete(ctx, "", templateID)
}

func (r *Repository) delete(ctx context.Context, projectID, templateID string) error {
	// Under the scope's lock, so it cannot run under an AddVersion.
	return r.inTx(ctx, projectID, "delete template", func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM templates
			WHERE project_id IS NOT DISTINCT FROM NULLIF($1::text, '')::uuid AND template_id = $2`, projectID, templateID)
		if err != nil {
			return fmt.Errorf("manifestrepo: delete template: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// DeleteProject removes every template of a deleted Project, and with them
// their publications. It is idempotent.
func (r *Repository) DeleteProject(ctx context.Context, projectID string) error {
	if projectID == "" {
		return errNoProject
	}
	return r.inTx(ctx, projectID, "delete project", func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO deleted_projects (project_id) VALUES ($1) ON CONFLICT DO NOTHING`, projectID); err != nil {
			return fmt.Errorf("manifestrepo: mark project: %w", err)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM templates WHERE project_id = $1`, projectID); err != nil {
			return fmt.Errorf("manifestrepo: delete templates: %w", err)
		}
		return nil
	})
}
