package database

import (
	"context"
	"iter"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
	"github.com/lon9/minerva/sdk/go/internal/paging"
)

// CreateDatabase creates a Database in the Environment named by req. It
// retries while the server answers UNAVAILABLE (the Environment's Namespace
// is not there yet) up to the configured attempts, then returns the last error.
// Provisioning continues after it returns: follow it with GetDatabase.
func (c *Client) CreateDatabase(ctx context.Context, req *databasev1.CreateDatabaseRequest) (*databasev1.Database, error) {
	var lastErr error
	for attempt := 1; attempt <= c.createAttempts; attempt++ {
		db, err := c.svc.CreateDatabase(ctx, req)
		if status.Code(err) != codes.Unavailable {
			return db, err
		}
		lastErr = err
		if attempt == c.createAttempts {
			break
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(c.createBackoff):
		}
	}
	return nil, lastErr
}

// GetDatabase returns the Database identified by databaseID.
func (c *Client) GetDatabase(ctx context.Context, projectID, environmentID, databaseID string) (*databasev1.Database, error) {
	return c.svc.GetDatabase(ctx, &databasev1.GetDatabaseRequest{ProjectId: projectID, EnvironmentId: environmentID, DatabaseId: databaseID})
}

// ListDatabases lazily iterates every Database in the Environment.
func (c *Client) ListDatabases(ctx context.Context, projectID, environmentID string) iter.Seq2[*databasev1.Database, error] {
	return paging.All(func(pageToken string) ([]*databasev1.Database, string, error) {
		resp, err := c.svc.ListDatabases(ctx, &databasev1.ListDatabasesRequest{ProjectId: projectID, EnvironmentId: environmentID, PageToken: pageToken})
		if err != nil {
			return nil, "", err
		}
		return resp.Databases, resp.NextPageToken, nil
	})
}

// UpdateDatabase changes only the fields named in req.UpdateMask, taken from req.Resource.
func (c *Client) UpdateDatabase(ctx context.Context, req *databasev1.UpdateDatabaseRequest) (*databasev1.Database, error) {
	return c.svc.UpdateDatabase(ctx, req)
}

// DeleteDatabase permanently deletes the Database with its data. The response
// names the ConfigRevisions whose database_refs pointed at it.
func (c *Client) DeleteDatabase(ctx context.Context, projectID, environmentID, databaseID string) (*databasev1.DeleteDatabaseResponse, error) {
	return c.svc.DeleteDatabase(ctx, &databasev1.DeleteDatabaseRequest{ProjectId: projectID, EnvironmentId: environmentID, DatabaseId: databaseID})
}

// StopDatabase hibernates the Database: Pods are removed, volumes stay.
func (c *Client) StopDatabase(ctx context.Context, projectID, environmentID, databaseID string) (*databasev1.Database, error) {
	return c.svc.StopDatabase(ctx, &databasev1.StopDatabaseRequest{ProjectId: projectID, EnvironmentId: environmentID, DatabaseId: databaseID})
}

// StartDatabase resumes a stopped Database.
func (c *Client) StartDatabase(ctx context.Context, projectID, environmentID, databaseID string) (*databasev1.Database, error) {
	return c.svc.StartDatabase(ctx, &databasev1.StartDatabaseRequest{ProjectId: projectID, EnvironmentId: environmentID, DatabaseId: databaseID})
}

// GetConnectionInfo returns how to reach the Database, without the password.
func (c *Client) GetConnectionInfo(ctx context.Context, projectID, environmentID, databaseID string) (*databasev1.ConnectionInfo, error) {
	return c.svc.GetConnectionInfo(ctx, &databasev1.GetConnectionInfoRequest{ProjectId: projectID, EnvironmentId: environmentID, DatabaseId: databaseID})
}

// ReadDatabaseCredentials returns the owner's password in plaintext. Every
// call is audited server-side.
func (c *Client) ReadDatabaseCredentials(ctx context.Context, projectID, environmentID, databaseID string) (*databasev1.DatabaseCredentials, error) {
	return c.svc.ReadDatabaseCredentials(ctx, &databasev1.ReadDatabaseCredentialsRequest{ProjectId: projectID, EnvironmentId: environmentID, DatabaseId: databaseID})
}

// RotateDatabaseCredentials replaces the owner's password. The response names
// the ConfigRevisions that expose the credentials; Pods holding the old value
// keep it until they restart.
func (c *Client) RotateDatabaseCredentials(ctx context.Context, projectID, environmentID, databaseID string) (*databasev1.RotateDatabaseCredentialsResponse, error) {
	return c.svc.RotateDatabaseCredentials(ctx, &databasev1.RotateDatabaseCredentialsRequest{ProjectId: projectID, EnvironmentId: environmentID, DatabaseId: databaseID})
}

// ListBackups lazily iterates the Database's base backups, scheduled and manual.
func (c *Client) ListBackups(ctx context.Context, projectID, environmentID, databaseID string) iter.Seq2[*databasev1.Backup, error] {
	return paging.All(func(pageToken string) ([]*databasev1.Backup, string, error) {
		resp, err := c.svc.ListBackups(ctx, &databasev1.ListBackupsRequest{
			ProjectId: projectID, EnvironmentId: environmentID, DatabaseId: databaseID, PageToken: pageToken,
		})
		if err != nil {
			return nil, "", err
		}
		return resp.Backups, resp.NextPageToken, nil
	})
}

// TriggerBackup starts a base backup now and returns it; follow it with ListBackups.
func (c *Client) TriggerBackup(ctx context.Context, projectID, environmentID, databaseID string) (*databasev1.Backup, error) {
	return c.svc.TriggerBackup(ctx, &databasev1.TriggerBackupRequest{ProjectId: projectID, EnvironmentId: environmentID, DatabaseId: databaseID})
}

// GetUsage reports the Database's storage and connection use.
func (c *Client) GetUsage(ctx context.Context, projectID, environmentID, databaseID string) (*databasev1.DatabaseUsage, error) {
	return c.svc.GetUsage(ctx, &databasev1.GetUsageRequest{ProjectId: projectID, EnvironmentId: environmentID, DatabaseId: databaseID})
}

// ListRestorePoints says how far back the Database can be restored to.
func (c *Client) ListRestorePoints(ctx context.Context, projectID, environmentID, databaseID string) (*databasev1.RestorePoints, error) {
	return c.svc.ListRestorePoints(ctx, &databasev1.ListRestorePointsRequest{ProjectId: projectID, EnvironmentId: environmentID, DatabaseId: databaseID})
}

// GetLimits returns the Project's Database count and total storage (GB) limits
// with how much of each is used.
func (c *Client) GetLimits(ctx context.Context, projectID string) ([]*commonv1.ResourceLimit, error) {
	resp, err := c.svc.GetLimits(ctx, &databasev1.GetLimitsRequest{ProjectId: projectID})
	if err != nil {
		return nil, err
	}
	return resp.Limits, nil
}
