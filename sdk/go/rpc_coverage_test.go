package paas_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	// Every proto package the SDK wraps must be linked in so the registry
	// below sees its services. Importing the SDK facades does that.
	_ "github.com/lon9/minerva/sdk/go"
	_ "github.com/lon9/minerva/sdk/go/operator"
)

// notInSDK lists services the SDK intentionally does not wrap, each with the
// reason. A service absent from this list must have every RPC called from a
// non-test file under sdk/go; the test fails when a new RPC is added to a
// proto without an SDK method (IMP-30).
var notInSDK = map[string]string{
	"paas.secret.v1.SecretPlatformService":           "called only by config-admin on a user's behalf (ADR-0156)",
	"paas.manifest.v1.ManifestService":               "the Web Console's and MCP's apply path; SDK users apply with sdk/go/manifest (ADR-0179)",
	"paas.manifest.v1.ManifestPlatformAdminService":  "Operator surface, out of scope (ADR-0152 Operator SDK)",
	"paas.audit.v1.AuditIngestService":               "internal-only ingest, no CLI/SDK surface (audit-log-design.md 5)",
	"paas.notification.v1.NotificationIngestService": "internal-only ingest for trusted system services",
	"paas.metering.v1.UsageSourceService":            "implemented by each service for the metering collector to call, not a client surface",
	"paas.serviceoperator.v1.ServiceOperatorService": "implemented by each service for project-admin to call, not a client surface",
	"paas.iam.v1.IamWorkloadIdentityService":         "called by workloads with their projected SA token, not through the SDK's gateway client",
	"paas.application.v1.ApplicationPlatformService": "called only by trusted system services (Project Service etc.), see notInSDKRPC for the Operator-facing RPCs",
}

// notInSDKRPC lists single RPCs of otherwise wrapped services that only
// trusted system services call, each with the reason.
var notInSDKRPC = map[string]string{
	"paas.function.v1.FunctionPlatformService/VerifyFunctionOwnership":    "trusted-system-service guard (IAM Binding ownership check)",
	"paas.iam.v1.IamAuthzService/CheckPermissionForPrincipals":            "hot path for notification-worker, a trusted system service",
	"paas.iam.v1.IamPlatformAdminService/ResolveProjectAgent":             "called by the workload-identity path inside the mesh (ADR-0132)",
	"paas.iam.v1.IamPlatformAdminService/CheckRevokedMcpClients":          "trusted-system-service only: project closes the Tasks of removed agents (ADR-0169)",
	"paas.project.v1.ProjectPlatformAdminService/GetEnvironmentPlacement": "trusted-system-service only; Operators are out of scope (ADR-0132)",
	"paas.project.v1.ProjectPlatformAdminService/ReconcileQuota":          "trusted-system-service only (quota reconciler)",
	"paas.project.v1.ProjectPlatformAdminService/CheckTaskOpen":           "trusted-system-service only: services check a task_id with it (ADR-0157)",
}

func TestSDKCoversEveryProtoRPC(t *testing.T) {
	// Arrange: the text of every non-test SDK source file.
	var src strings.Builder
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		src.Write(b)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	text := src.String()

	// Act: every RPC of every registered paas service.
	var missing []string
	protoregistry.GlobalFiles.RangeFiles(func(fd protoreflect.FileDescriptor) bool {
		services := fd.Services()
		for i := 0; i < services.Len(); i++ {
			svc := services.Get(i)
			if !strings.HasPrefix(string(svc.FullName()), "paas.") {
				continue
			}
			if _, skip := notInSDK[string(svc.FullName())]; skip {
				continue
			}
			for j := 0; j < svc.Methods().Len(); j++ {
				name := string(svc.Methods().Get(j).Name())
				if _, skip := notInSDKRPC[string(svc.FullName())+"/"+name]; skip {
					continue
				}
				if !regexp.MustCompile(`\.` + name + `\(`).MatchString(text) {
					missing = append(missing, string(svc.FullName())+"/"+name)
				}
			}
		}
		return true
	})

	// Assert
	sort.Strings(missing)
	for _, m := range missing {
		t.Errorf("RPC %s has no SDK method (wrap it, or list its service in notInSDK with a reason)", m)
	}
}
