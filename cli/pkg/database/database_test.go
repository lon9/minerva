package database_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/cli/pkg/clitest"

	"google.golang.org/protobuf/types/known/timestamppb"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
)

type fakeDatabaseServer struct {
	databasev1.UnimplementedDatabaseServiceServer

	current *databasev1.Database

	created   *databasev1.CreateDatabaseRequest
	updated   *databasev1.UpdateDatabaseRequest
	deleted   *databasev1.DeleteDatabaseRequest
	stopped   *databasev1.StopDatabaseRequest
	started   *databasev1.StartDatabaseRequest
	rotated   *databasev1.RotateDatabaseCredentialsRequest
	triggered *databasev1.TriggerBackupRequest
	read      *databasev1.ReadDatabaseCredentialsRequest
	noSample  bool
}

func (f *fakeDatabaseServer) CreateDatabase(_ context.Context, r *databasev1.CreateDatabaseRequest) (*databasev1.Database, error) {
	f.created = r
	return &databasev1.Database{DatabaseId: "db-1", Name: r.Name, DisplayName: r.DisplayName, Version: "17", Plan: r.Plan, StorageGb: r.StorageGb,
		Status: &databasev1.DatabaseStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS}}, nil
}

func (f *fakeDatabaseServer) GetDatabase(_ context.Context, r *databasev1.GetDatabaseRequest) (*databasev1.Database, error) {
	if f.current != nil {
		return f.current, nil
	}
	return &databasev1.Database{DatabaseId: r.DatabaseId, Etag: "e1", DisplayName: "main", Version: "17", Plan: databasev1.DatabasePlan_DATABASE_PLAN_SMALL, StorageGb: 20,
		Status: &databasev1.DatabaseStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, Endpoint: &databasev1.DatabaseEndpoint{Host: "db-1-rw", Port: 5432}}}, nil
}

func (f *fakeDatabaseServer) ListDatabases(context.Context, *databasev1.ListDatabasesRequest) (*databasev1.ListDatabasesResponse, error) {
	return &databasev1.ListDatabasesResponse{Databases: []*databasev1.Database{
		{DatabaseId: "db-1", Name: "main-db", DisplayName: "main", Version: "17", Plan: databasev1.DatabasePlan_DATABASE_PLAN_NANO, StorageGb: 5, HighAvailability: true,
			Status: &databasev1.DatabaseStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_STOPPED}},
	}}, nil
}

func (f *fakeDatabaseServer) UpdateDatabase(_ context.Context, r *databasev1.UpdateDatabaseRequest) (*databasev1.Database, error) {
	f.updated = r
	return r.Resource, nil
}

func (f *fakeDatabaseServer) DeleteDatabase(_ context.Context, r *databasev1.DeleteDatabaseRequest) (*databasev1.DeleteDatabaseResponse, error) {
	f.deleted = r
	return &databasev1.DeleteDatabaseResponse{ReferencingConfigRevisions: []string{"cfg-7"}}, nil
}

func (f *fakeDatabaseServer) StopDatabase(_ context.Context, r *databasev1.StopDatabaseRequest) (*databasev1.Database, error) {
	f.stopped = r
	return &databasev1.Database{DatabaseId: r.DatabaseId, Suspended: true, Status: &databasev1.DatabaseStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS}}, nil
}

func (f *fakeDatabaseServer) StartDatabase(_ context.Context, r *databasev1.StartDatabaseRequest) (*databasev1.Database, error) {
	f.started = r
	return &databasev1.Database{DatabaseId: r.DatabaseId}, nil
}

func (f *fakeDatabaseServer) GetConnectionInfo(context.Context, *databasev1.GetConnectionInfoRequest) (*databasev1.ConnectionInfo, error) {
	return &databasev1.ConnectionInfo{Host: "db-1-rw", Port: 5432, Dbname: "app", User: "app", CaCert: "-----BEGIN CERTIFICATE-----", Uri: "postgresql://app@db-1-rw:5432/app?sslmode=verify-full"}, nil
}

func (f *fakeDatabaseServer) ReadDatabaseCredentials(_ context.Context, r *databasev1.ReadDatabaseCredentialsRequest) (*databasev1.DatabaseCredentials, error) {
	f.read = r
	return &databasev1.DatabaseCredentials{User: "app", Password: "s3cret-pw", Uri: "postgresql://app:s3cret-pw@db-1-rw:5432/app"}, nil
}

func (f *fakeDatabaseServer) RotateDatabaseCredentials(_ context.Context, r *databasev1.RotateDatabaseCredentialsRequest) (*databasev1.RotateDatabaseCredentialsResponse, error) {
	f.rotated = r
	return &databasev1.RotateDatabaseCredentialsResponse{ReferencingConfigRevisions: []string{"cfg-7", "cfg-9"}}, nil
}

func (f *fakeDatabaseServer) ListBackups(context.Context, *databasev1.ListBackupsRequest) (*databasev1.ListBackupsResponse, error) {
	return &databasev1.ListBackupsResponse{Backups: []*databasev1.Backup{
		{BackupId: "b-1", Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, Reason: "Completed"}, Manual: true, StartTime: timestamppb.New(time.Date(2026, 10, 1, 3, 0, 0, 0, time.UTC))},
		{BackupId: "b-2", Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_FAILED, Reason: "Failed", Message: "s3 down"}},
	}}, nil
}

func (f *fakeDatabaseServer) TriggerBackup(_ context.Context, r *databasev1.TriggerBackupRequest) (*databasev1.Backup, error) {
	f.triggered = r
	return &databasev1.Backup{BackupId: "b-3", Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, Reason: "Pending"}, Manual: true}, nil
}

func (f *fakeDatabaseServer) ListRestorePoints(context.Context, *databasev1.ListRestorePointsRequest) (*databasev1.RestorePoints, error) {
	return &databasev1.RestorePoints{
		EarliestRecoveryTime:     timestamppb.New(time.Date(2026, 10, 2, 0, 0, 0, 0, time.UTC)),
		LastSuccessfulBackupTime: timestamppb.New(time.Date(2026, 10, 9, 3, 0, 0, 0, time.UTC)),
	}, nil
}

func (f *fakeDatabaseServer) GetUsage(context.Context, *databasev1.GetUsageRequest) (*databasev1.DatabaseUsage, error) {
	if f.noSample {
		return &databasev1.DatabaseUsage{StorageProvisionedGb: 20}, nil
	}
	used, conns := int64(5<<30), int32(7)
	return &databasev1.DatabaseUsage{
		StorageProvisionedGb:     20,
		StorageUsedBytes:         &used,
		Connections:              &conns,
		SampleTime:               timestamppb.New(time.Date(2026, 10, 9, 4, 0, 0, 0, time.UTC)),
		LastSuccessfulBackupTime: timestamppb.New(time.Date(2026, 10, 9, 3, 0, 0, 0, time.UTC)),
	}, nil
}

var scope = []string{"--project", "p1", "--environment", "e1"}

func args(parts ...string) []string { return append(append([]string{"databases"}, parts...), scope...) }

func TestCreate_MapsFlagsToTheRequest(t *testing.T) {
	// Arrange
	fake := &fakeDatabaseServer{}
	f, out := newTestFactory(t, fake)

	// Act
	err := execDatabaseCommand(t, f, out, args("create", "--name", "main", "--plan", "small", "--storage-gb", "20", "--version", "16", "--high-availability", "--extension", "vector")...)

	// Assert
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	r := fake.created
	if r.ProjectId != "p1" || r.EnvironmentId != "e1" || r.Name != "main" || r.Plan != databasev1.DatabasePlan_DATABASE_PLAN_SMALL ||
		r.StorageGb != 20 || r.Version != "16" || !r.HighAvailability || strings.Join(r.Extensions, ",") != "vector" {
		t.Errorf("request = %v", r)
	}
	if r.DeletionProtection != nil {
		t.Errorf("deletion_protection = %v, want unset so the server default (true) applies", *r.DeletionProtection)
	}
	if !strings.Contains(out.String(), "db-1") || !strings.Contains(out.String(), "In progress") {
		t.Errorf("output = %q", out.String())
	}
}

func TestCreate_SendsDeletionProtectionOnlyWhenGiven(t *testing.T) {
	// Arrange
	fake := &fakeDatabaseServer{}
	f, out := newTestFactory(t, fake)

	// Act
	err := execDatabaseCommand(t, f, out, args("create", "--name", "main", "--plan", "nano", "--storage-gb", "5", "--deletion-protection=false")...)

	// Assert
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if fake.created.DeletionProtection == nil || *fake.created.DeletionProtection {
		t.Errorf("deletion_protection = %v, want explicit false", fake.created.DeletionProtection)
	}
}

func TestCreate_RejectsAnUnknownPlanBeforeCallingTheServer(t *testing.T) {
	// Arrange
	fake := &fakeDatabaseServer{}
	f, out := newTestFactory(t, fake)

	// Act
	err := execDatabaseCommand(t, f, out, args("create", "--name", "main", "--plan", "huge", "--storage-gb", "5")...)

	// Assert
	if err == nil || !strings.Contains(err.Error(), "nano, small, medium") {
		t.Errorf("err = %v, want the valid plans listed", err)
	}
	if fake.created != nil {
		t.Error("server was called")
	}
}

func TestCreate_RequiresNamePlanAndStorage(t *testing.T) {
	for _, missing := range [][]string{
		{"--plan", "nano", "--storage-gb", "5"},
		{"--name", "main", "--storage-gb", "5"},
		{"--name", "main", "--plan", "nano"},
	} {
		// Arrange
		f, out := newTestFactory(t, &fakeDatabaseServer{})

		// Act
		err := execDatabaseCommand(t, f, out, args(append([]string{"create"}, missing...)...)...)

		// Assert
		if err == nil {
			t.Errorf("create %v succeeded, want a required-flag error", missing)
		}
	}
}

func TestRestore_CreatesFromTheSourceAtATargetTime(t *testing.T) {
	// Arrange
	fake := &fakeDatabaseServer{}
	f, out := newTestFactory(t, fake)

	// Act
	err := execDatabaseCommand(t, f, out, args("restore", srcDBID, "--name", "copy", "--plan", "small", "--storage-gb", "20", "--target-time", "2026-10-05T12:00:00Z")...)

	// Assert
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	rf := fake.created.RestoreFrom
	if rf.GetDatabaseId() != srcDBID || rf.GetTargetTime().AsTime() != time.Date(2026, 10, 5, 12, 0, 0, 0, time.UTC) {
		t.Errorf("restore_from = %v", rf)
	}
}

func TestRestore_OmittingTargetTimeMeansTheLatest(t *testing.T) {
	// Arrange
	fake := &fakeDatabaseServer{}
	f, out := newTestFactory(t, fake)

	// Act
	err := execDatabaseCommand(t, f, out, args("restore", srcDBID, "--name", "copy", "--plan", "small", "--storage-gb", "20")...)

	// Assert
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	if fake.created.RestoreFrom.GetTargetTime() != nil {
		t.Errorf("target_time = %v, want unset", fake.created.RestoreFrom.TargetTime)
	}
}

// A deleted Database can be restored for 7 days (ADR-0118) but is in no listing, and neither is
// one of another Environment, so the id goes to the server as it is.
func TestRestore_TakesTheIDOfADatabaseThatIsNotListed(t *testing.T) {
	// Arrange
	const deletedID = "db-71xob8m6sm"
	fake := &fakeDatabaseServer{}
	f, out := newTestFactory(t, fake)

	// Act
	err := execDatabaseCommand(t, f, out, args("restore", deletedID, "--name", "copy", "--plan", "small", "--storage-gb", "20")...)

	// Assert
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got := fake.created.RestoreFrom.GetDatabaseId(); got != deletedID {
		t.Errorf("restore_from = %q, want %q", got, deletedID)
	}
}

func TestRestore_RejectsANameThatMatchesNothing(t *testing.T) {
	// Arrange
	fake := &fakeDatabaseServer{}
	f, out := newTestFactory(t, fake)

	// Act
	err := execDatabaseCommand(t, f, out, args("restore", "gone", "--name", "copy", "--plan", "small", "--storage-gb", "20")...)

	// Assert
	if err == nil || !strings.Contains(err.Error(), `no Database named "gone"`) {
		t.Errorf("err = %v", err)
	}
	if fake.created != nil {
		t.Error("server was called")
	}
}

func TestRestore_RejectsAMalformedTargetTime(t *testing.T) {
	// Arrange
	fake := &fakeDatabaseServer{}
	f, out := newTestFactory(t, fake)

	// Act
	err := execDatabaseCommand(t, f, out, args("restore", srcDBID, "--name", "copy", "--plan", "small", "--storage-gb", "20", "--target-time", "yesterday")...)

	// Assert
	if err == nil || !strings.Contains(err.Error(), "RFC 3339") {
		t.Errorf("err = %v", err)
	}
	if fake.created != nil {
		t.Error("server was called")
	}
}

func TestList_PrintsTheTable(t *testing.T) {
	// Arrange
	f, out := newTestFactory(t, &fakeDatabaseServer{})

	// Act
	err := execDatabaseCommand(t, f, out, args("list")...)

	// Assert
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	for _, want := range []string{"ID", "NAME", "VERSION", "PLAN", "STORAGE_GB", "HA", "STATUS", "db-1", "main", "nano", "Stopped"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output missing %q:\n%s", want, out.String())
		}
	}
}

func TestGet_ShowsTheEndpoint(t *testing.T) {
	// Arrange
	f, out := newTestFactory(t, &fakeDatabaseServer{})

	// Act
	err := execDatabaseCommand(t, f, out, args("get", dbID)...)

	// Assert
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if !strings.Contains(out.String(), "db-1-rw:5432") || !strings.Contains(out.String(), "Available") {
		t.Errorf("output = %q", out.String())
	}
}

func TestUpdate_SendsOnlyTheChangedFieldsInTheMask(t *testing.T) {
	// Arrange
	fake := &fakeDatabaseServer{}
	f, out := newTestFactory(t, fake)

	// Act
	err := execDatabaseCommand(t, f, out, args("update", dbID, "--storage-gb", "50", "--high-availability=false")...)

	// Assert
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	r := fake.updated
	if r.Resource.Etag != "e1" {
		t.Errorf("etag = %q, want the one read", r.Resource.Etag)
	}
	if r.DatabaseId != dbID || r.Resource.StorageGb != 50 || r.Resource.HighAvailability {
		t.Errorf("request = %v", r)
	}
	if got := strings.Join(r.UpdateMask.Paths, ","); got != "storage_gb,high_availability" {
		t.Errorf("mask = %q", got)
	}
}

func TestUpdate_MapsEveryUpdatableFlagToItsMaskPath(t *testing.T) {
	// Arrange
	fake := &fakeDatabaseServer{}
	f, out := newTestFactory(t, fake)

	// Act
	err := execDatabaseCommand(t, f, out, args("update", dbID, "--display-name", "renamed", "--version", "18", "--plan", "medium", "--deletion-protection=false", "--extension", "vector")...)

	// Assert
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	r := fake.updated
	if strings.Join(r.Resource.Extensions, ",") != "vector" {
		t.Errorf("extensions = %v", r.Resource.Extensions)
	}
	if r.Resource.DisplayName != "renamed" || r.Resource.Version != "18" || r.Resource.Plan != databasev1.DatabasePlan_DATABASE_PLAN_MEDIUM || r.Resource.DeletionProtection {
		t.Errorf("database = %v", r.Resource)
	}
	if got := strings.Join(r.UpdateMask.Paths, ","); got != "display_name,version,plan,deletion_protection,extensions" {
		t.Errorf("mask = %q", got)
	}
}

func TestUpdate_WithoutAnyFlagFailsWithoutCallingTheServer(t *testing.T) {
	// Arrange
	fake := &fakeDatabaseServer{}
	f, out := newTestFactory(t, fake)

	// Act
	err := execDatabaseCommand(t, f, out, args("update", dbID)...)

	// Assert
	if err == nil || !strings.Contains(err.Error(), "nothing to update") {
		t.Errorf("err = %v", err)
	}
	if fake.updated != nil {
		t.Error("server was called")
	}
}

func TestDelete_WithYesDeletesAndReportsReferencingConfigRevisions(t *testing.T) {
	// Arrange
	fake := &fakeDatabaseServer{}
	f, out := newTestFactory(t, fake)

	// Act
	err := execDatabaseCommand(t, f, out, args("delete", dbID, "--yes")...)

	// Assert
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	if fake.deleted.DatabaseId != dbID {
		t.Errorf("deleted = %v", fake.deleted)
	}
	if !strings.Contains(out.String(), "Deleted Database "+dbID) || !strings.Contains(out.String(), "cfg-7") {
		t.Errorf("output = %q", out.String())
	}
}

// The id is the only way to restore a deleted Database, and nothing shows it afterwards.
func TestDelete_ByNameShowsHowToRestoreItByID(t *testing.T) {
	// Arrange
	f, out := newTestFactory(t, &fakeDatabaseServer{})

	// Act
	err := execDatabaseCommand(t, f, out, args("delete", "main-db", "--yes")...)

	// Assert
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	if !strings.Contains(out.String(), "minerva databases restore db-1 ") || !strings.Contains(out.String(), "7 days") {
		t.Errorf("output = %q", out.String())
	}
}

func TestStopAndStart_CallTheirRPCs(t *testing.T) {
	// Arrange
	fake := &fakeDatabaseServer{}
	f, out := newTestFactory(t, fake)

	// Act
	stopErr := execDatabaseCommand(t, f, out, args("stop", dbID)...)
	startErr := execDatabaseCommand(t, f, out, args("start", dbID)...)

	// Assert
	if stopErr != nil || startErr != nil {
		t.Fatalf("stop=%v start=%v", stopErr, startErr)
	}
	if fake.stopped.DatabaseId != dbID || fake.started.DatabaseId != dbID {
		t.Errorf("stopped=%v started=%v", fake.stopped, fake.started)
	}
}

func TestConnection_PrintsTheConnectionInfoWithoutAPassword(t *testing.T) {
	// Arrange
	f, out := newTestFactory(t, &fakeDatabaseServer{})

	// Act
	err := execDatabaseCommand(t, f, out, args("connection", dbID)...)

	// Assert
	if err != nil {
		t.Fatalf("connection: %v", err)
	}
	if !strings.Contains(out.String(), "postgresql://app@db-1-rw:5432/app?sslmode=verify-full") {
		t.Errorf("output = %q", out.String())
	}
	if strings.Contains(out.String(), "pw") {
		t.Errorf("output leaks a password: %q", out.String())
	}
}

func TestCredentialsRead_PrintsThePassword(t *testing.T) {
	// Arrange
	fake := &fakeDatabaseServer{}
	f, out := newTestFactory(t, fake)

	// Act
	err := execDatabaseCommand(t, f, out, args("credentials", "read", dbID)...)

	// Assert
	if err != nil {
		t.Fatalf("credentials read: %v", err)
	}
	if fake.read.DatabaseId != dbID || !strings.Contains(out.String(), "s3cret-pw") {
		t.Errorf("read=%v output=%q", fake.read, out.String())
	}
}

func TestCredentialsRotate_WithYesRotatesAndListsTheConfigRevisionsToRedeploy(t *testing.T) {
	// Arrange
	fake := &fakeDatabaseServer{}
	f, out := newTestFactory(t, fake)

	// Act
	err := execDatabaseCommand(t, f, out, args("credentials", "rotate", dbID, "--yes")...)

	// Assert
	if err != nil {
		t.Fatalf("credentials rotate: %v", err)
	}
	if fake.rotated.DatabaseId != dbID {
		t.Errorf("rotated = %v", fake.rotated)
	}
	if !strings.Contains(out.String(), "cfg-7") || !strings.Contains(out.String(), "cfg-9") || !strings.Contains(out.String(), "Restart") {
		t.Errorf("output = %q", out.String())
	}
}

func TestBackupsList_PrintsTheBackups(t *testing.T) {
	// Arrange
	f, out := newTestFactory(t, &fakeDatabaseServer{})

	// Act
	err := execDatabaseCommand(t, f, out, args("backups", "list", dbID)...)

	// Assert
	if err != nil {
		t.Fatalf("backups list: %v", err)
	}
	for _, want := range []string{"b-1", "Available", "manual", "b-2", "Failed", "s3 down"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output missing %q:\n%s", want, out.String())
		}
	}
}

func TestBackupsCreate_TriggersABackup(t *testing.T) {
	// Arrange
	fake := &fakeDatabaseServer{}
	f, out := newTestFactory(t, fake)

	// Act
	err := execDatabaseCommand(t, f, out, args("backups", "create", dbID)...)

	// Assert
	if err != nil {
		t.Fatalf("backups create: %v", err)
	}
	if fake.triggered.DatabaseId != dbID || !strings.Contains(out.String(), "b-3") {
		t.Errorf("triggered=%v output=%q", fake.triggered, out.String())
	}
}

func TestRestorePoints_PrintsTheWindow(t *testing.T) {
	// Arrange
	f, out := newTestFactory(t, &fakeDatabaseServer{})

	// Act
	err := execDatabaseCommand(t, f, out, args("restore-points", dbID)...)

	// Assert
	if err != nil {
		t.Fatalf("restore-points: %v", err)
	}
	if !strings.Contains(out.String(), "2026-10-02T00:00:00Z") || !strings.Contains(out.String(), "2026-10-09T03:00:00Z") {
		t.Errorf("output = %q", out.String())
	}
}

func TestUsage_PrintsTheMeasuredFootprint(t *testing.T) {
	// Arrange
	f, out := newTestFactory(t, &fakeDatabaseServer{})

	// Act
	err := execDatabaseCommand(t, f, out, args("usage", dbID)...)

	// Assert
	if err != nil {
		t.Fatalf("usage: %v", err)
	}
	for _, want := range []string{"20", "5.0 GiB", "7", "2026-10-09T04:00:00Z", "2026-10-09T03:00:00Z"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q: %q", want, out.String())
		}
	}
}

func TestUsage_ShowsADashForWhatWasNotMeasured(t *testing.T) {
	// Arrange
	f, out := newTestFactory(t, &fakeDatabaseServer{noSample: true})

	// Act
	err := execDatabaseCommand(t, f, out, args("usage", dbID)...)

	// Assert
	if err != nil {
		t.Fatalf("usage: %v", err)
	}
	if strings.Contains(out.String(), "0 B") || strings.Contains(out.String(), "GiB") {
		t.Errorf("an unmeasured size must not read as zero: %q", out.String())
	}
	if !strings.Contains(out.String(), "-") {
		t.Errorf("output has no placeholder: %q", out.String())
	}
}

func TestByName_ResolvesTheNameToTheDatabaseID(t *testing.T) {
	// Arrange (the fake lists the Database named "main-db" as db-1)
	fake := &fakeDatabaseServer{}
	f, out := newTestFactory(t, fake)

	// Act
	updateErr := execDatabaseCommand(t, f, out, args("update", "main-db", "--storage-gb", "50")...)
	deleteErr := execDatabaseCommand(t, f, out, args("delete", "main-db", "--yes")...)
	unknownErr := execDatabaseCommand(t, f, out, args("get", "nope")...)

	// Assert
	if updateErr != nil || fake.updated.GetDatabaseId() != "db-1" {
		t.Errorf("update: err=%v got %+v", updateErr, fake.updated)
	}
	if deleteErr != nil || fake.deleted.GetDatabaseId() != "db-1" {
		t.Errorf("delete: err=%v got %+v", deleteErr, fake.deleted)
	}
	if unknownErr == nil {
		t.Error("get of an unknown name: expected an error")
	}
}

func TestOperationsByName_ResolveTheNameToTheDatabaseID(t *testing.T) {
	// Arrange (the fake lists the Database named "main-db" as db-1)
	fake := &fakeDatabaseServer{}
	f, out := newTestFactory(t, fake)

	// Act
	stopErr := execDatabaseCommand(t, f, out, args("stop", "main-db")...)
	startErr := execDatabaseCommand(t, f, out, args("start", "main-db")...)
	readErr := execDatabaseCommand(t, f, out, args("credentials", "read", "main-db")...)
	rotateErr := execDatabaseCommand(t, f, out, args("credentials", "rotate", "main-db", "--yes")...)
	backupErr := execDatabaseCommand(t, f, out, args("backups", "create", "main-db")...)
	restoreErr := execDatabaseCommand(t, f, out, args("restore", "main-db", "--name", "copy", "--plan", "small", "--storage-gb", "20")...)

	// Assert
	for name, tc := range map[string]struct {
		err error
		id  string
	}{
		"stop":               {stopErr, fake.stopped.GetDatabaseId()},
		"start":              {startErr, fake.started.GetDatabaseId()},
		"credentials read":   {readErr, fake.read.GetDatabaseId()},
		"credentials rotate": {rotateErr, fake.rotated.GetDatabaseId()},
		"backups create":     {backupErr, fake.triggered.GetDatabaseId()},
	} {
		if tc.err != nil || tc.id != "db-1" {
			t.Errorf("%s: err=%v database id %q, want db-1", name, tc.err, tc.id)
		}
	}
	if restoreErr != nil {
		t.Fatalf("restore: %v", restoreErr)
	}
}

func TestCreate_WaitReturnsWhenTheDatabaseIsAvailable(t *testing.T) {
	// Arrange
	fake := &fakeDatabaseServer{}
	f, out := newTestFactory(t, fake)

	// Act
	err := execDatabaseCommand(t, f, out, args("create", "--name", "main", "--plan", "small", "--storage-gb", "20", "--wait")...)

	// Assert
	if err != nil {
		t.Fatalf("create --wait: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "Database db-1 is available") {
		t.Errorf("output lacks the success line:\n%s", out.String())
	}
}

func TestCreate_WaitFailsWithTheReasonWhenTheDatabaseFails(t *testing.T) {
	// Arrange
	fake := &fakeDatabaseServer{current: &databasev1.Database{DatabaseId: "db-1",
		Status: &databasev1.DatabaseStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_FAILED, Reason: "ClusterUnrecoverable"}}}
	f, out := newTestFactory(t, fake)

	// Act
	err := execDatabaseCommand(t, f, out, args("create", "--name", "main", "--plan", "small", "--storage-gb", "20", "--wait")...)

	// Assert
	if err == nil || !strings.Contains(err.Error(), "db-1") || !strings.Contains(err.Error(), "ClusterUnrecoverable") {
		t.Errorf("err = %v, want a failure naming the Database and the reason", err)
	}
}

func TestRestore_WaitReturnsWhenTheNewDatabaseIsAvailable(t *testing.T) {
	// Arrange
	fake := &fakeDatabaseServer{}
	f, out := newTestFactory(t, fake)

	// Act
	err := execDatabaseCommand(t, f, out, args("restore", "00000000-0000-4000-8000-000000000001", "--name", "copy", "--plan", "small", "--storage-gb", "20", "--wait")...)

	// Assert
	if err != nil || !strings.Contains(out.String(), "is available") {
		t.Errorf("err=%v output:\n%s", err, out.String())
	}
}

func TestDatabaseCommands_WriteOneDocument(t *testing.T) {
	create := []string{"create", "--name", "main", "--plan", "small", "--storage-gb", "20"}
	for name, tt := range map[string]struct {
		args []string
		key  string
		want any
	}{
		"get":           {[]string{"get", "db-1"}, "databaseId", "db-1"},
		"create":        {create, "databaseId", "db-1"},
		"create --wait": {append(create[:len(create):len(create)], "--wait"), "databaseId", "db-1"},
		"delete":        {[]string{"delete", "db-1", "--yes"}, "referencingConfigRevisions", nil},
	} {
		t.Run(name, func(t *testing.T) {
			f, _ := newTestFactory(t, &fakeDatabaseServer{})

			stdout, _, err := clitest.ExecSplit(newTestRootCmd(f), args(append(tt.args, "-o", "json")...)...)

			if err != nil {
				t.Fatalf("err = %v", err)
			}
			doc := clitest.Document(t, stdout)
			if got, ok := doc[tt.key]; !ok || tt.want != nil && got != tt.want {
				t.Errorf("document = %v", doc)
			}
		})
	}
}

// A script that waited in vain still has to learn what it created.
func TestCreate_WaitThatFailsStillWritesTheDatabase(t *testing.T) {
	failed := &databasev1.Database{DatabaseId: "db-1", Status: &databasev1.DatabaseStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_FAILED}}
	f, _ := newTestFactory(t, &fakeDatabaseServer{current: failed})

	stdout, _, err := clitest.ExecSplit(newTestRootCmd(f), args("create", "--name", "main", "--plan", "small", "--storage-gb", "20", "--wait", "-o", "json")...)

	if err == nil {
		t.Error("err = nil, want the failure")
	}
	if doc := clitest.Document(t, stdout); doc["databaseId"] != "db-1" {
		t.Errorf("document = %v", doc)
	}
}
