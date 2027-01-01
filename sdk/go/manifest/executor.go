package manifest

import (
	"context"
	"fmt"

	"google.golang.org/protobuf/proto"

	"time"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	configv1 "github.com/lon9/minerva/proto/paas/config/v1"
	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	kvv1 "github.com/lon9/minerva/proto/paas/kv/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
	routingv1 "github.com/lon9/minerva/proto/paas/routing/v1"
	secretv1 "github.com/lon9/minerva/proto/paas/secret/v1"
	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"

	"github.com/lon9/minerva/sdk/go/application"
	"github.com/lon9/minerva/sdk/go/build"
	"github.com/lon9/minerva/sdk/go/config"
	"github.com/lon9/minerva/sdk/go/database"
	"github.com/lon9/minerva/sdk/go/function"
	"github.com/lon9/minerva/sdk/go/iam"
	"github.com/lon9/minerva/sdk/go/kv"
	"github.com/lon9/minerva/sdk/go/project"
	"github.com/lon9/minerva/sdk/go/pubsub"
	"github.com/lon9/minerva/sdk/go/release"
	"github.com/lon9/minerva/sdk/go/routing"
	"github.com/lon9/minerva/sdk/go/secret"
	"github.com/lon9/minerva/sdk/go/storage"
)

// ClientExecutor is the Executor backed by the SDK clients.
type ClientExecutor struct {
	Project     *project.Client
	Application *application.Client
	Function    *function.Client
	Database    *database.Client
	KV          *kv.Client
	PubSub      *pubsub.Client
	Storage     *storage.Client
	Routing     *routing.Client
	Config      *config.Client
	Secret      *secret.Client
	Build       *build.Client
	Releases    *release.Client
	IAM         *iam.Client
	// BuildWait and BuildPoll bound the wait for the Build of an external
	// image; zero uses the defaults.
	BuildWait time.Duration
	BuildPoll time.Duration
}

var _ Executor = ClientExecutor{}

// Create sends a request built by CreateRequest to the service of its type.
func (x ClientExecutor) Create(ctx context.Context, req proto.Message) (err error) {
	switch r := req.(type) {
	case *projectv1.CreateEnvironmentRequest:
		_, err = x.Project.CreateEnvironment(ctx, r)
	case *applicationv1.CreateApplicationRequest:
		_, err = x.Application.CreateApplication(ctx, r)
	case *functionv1.CreateFunctionRequest:
		_, err = x.Function.CreateFunction(ctx, r)
	case *applicationv1.CreateJobRequest:
		_, err = x.Application.CreateJob(ctx, r)
	case *applicationv1.CreateVolumeRequest:
		_, err = x.Application.CreateVolume(ctx, r)
	case *databasev1.CreateDatabaseRequest:
		_, err = x.Database.CreateDatabase(ctx, r)
	case *kvv1.CreateKVStoreRequest:
		_, err = x.KV.CreateKVStore(ctx, r)
	case *pubsubv1.CreateTopicRequest:
		_, err = x.PubSub.CreateTopic(ctx, r)
	case *pubsubv1.CreateSubscriptionRequest:
		_, err = x.PubSub.CreateSubscription(ctx, r)
	case *storagev1.CreateBucketRequest:
		_, err = x.Storage.CreateBucket(ctx, r)
	case *routingv1.CreateCustomDomainRequest:
		_, err = x.Routing.CreateCustomDomain(ctx, r)
	case *secretv1.CreateSecretRequest:
		_, err = x.Secret.CreateSecret(ctx, r)
	case *configv1.CreateConfigRevisionRequest:
		_, err = x.Config.CreateConfigRevision(ctx, r)
	case *iamv1.CreateServiceAccountRequest:
		_, err = x.IAM.CreateServiceAccount(ctx, r.ProjectId, r.Name, iam.WithoutClientCredentials(), iam.WithServiceAccountLabels(r.Labels))
	case *iamv1.CreateCustomRoleRequest:
		_, err = x.IAM.CreateCustomRole(ctx, r.ProjectId, r.Name, r.PermissionKeys, iam.WithRoleLabels(r.Labels))
	case *iamv1.CreateRoleBindingRequest:
		_, err = x.IAM.CreateRoleBinding(ctx, r.ProjectId, r.Principal, r.RoleId)
	case *iamv1.CreateWorkloadIdentityBindingRequest:
		switch {
		case r.FunctionId != "":
			_, err = x.IAM.CreateFunctionWorkloadIdentityBinding(ctx, r.ProjectId, r.ServiceAccountId, r.EnvironmentId, r.FunctionId)
		case r.JobId != "":
			_, err = x.IAM.CreateJobWorkloadIdentityBinding(ctx, r.ProjectId, r.ServiceAccountId, r.EnvironmentId, r.JobId)
		default:
			_, err = x.IAM.CreateWorkloadIdentityBinding(ctx, r.ProjectId, r.ServiceAccountId, r.EnvironmentId, r.ApplicationId)
		}
	default:
		err = fmt.Errorf("no create for %T", req)
	}
	return err
}

// Update sends a request built by UpdateRequest to the service of its type.
func (x ClientExecutor) Update(ctx context.Context, req proto.Message) (err error) {
	switch r := req.(type) {
	case *projectv1.UpdateEnvironmentRequest:
		_, err = x.Project.UpdateEnvironment(ctx, r)
	case *applicationv1.UpdateApplicationRequest:
		_, err = x.Application.UpdateApplication(ctx, r)
	case *functionv1.UpdateFunctionRequest:
		_, err = x.Function.UpdateFunction(ctx, r)
	case *applicationv1.UpdateJobRequest:
		_, err = x.Application.UpdateJob(ctx, r)
	case *applicationv1.UpdateVolumeRequest:
		_, err = x.Application.UpdateVolume(ctx, r)
	case *databasev1.UpdateDatabaseRequest:
		_, err = x.Database.UpdateDatabase(ctx, r)
	case *kvv1.UpdateKVStoreRequest:
		_, err = x.KV.UpdateKVStore(ctx, r)
	case *pubsubv1.UpdateTopicRequest:
		_, err = x.PubSub.UpdateTopic(ctx, r)
	case *pubsubv1.UpdateSubscriptionRequest:
		_, err = x.PubSub.UpdateSubscription(ctx, r)
	case *storagev1.UpdateBucketRequest:
		_, err = x.Storage.UpdateBucket(ctx, r)
	case *routingv1.UpdateCustomDomainRequest:
		_, err = x.Routing.UpdateCustomDomain(ctx, r)
	case *secretv1.UpdateSecretRequest:
		_, err = x.Secret.UpdateSecret(ctx, r)
	case *iamv1.UpdateCustomRoleRequest:
		// Only the keys ever differ: the name is the identity.
		_, err = x.IAM.UpdateCustomRolePermissions(ctx, r.RoleId, r.Resource.GetPermissionKeys(), r.Resource.GetEtag())
	default:
		err = fmt.Errorf("no update for %T", req)
	}
	return err
}

// liveIDField names the id field of each kind's live resource.
var liveIDField = map[Kind]string{
	KindEnvironment:  "environment_id",
	KindApplication:  "application_id",
	KindFunction:     "function_id",
	KindJob:          "job_id",
	KindVolume:       "volume_id",
	KindDatabase:     "database_id",
	KindKV:           "kv_store_id",
	KindTopic:        "topic_id",
	KindSubscription: "subscription_id",
	KindCustomDomain: "custom_domain_id",
	KindSecret:       "secret_id",
}

// Delete removes live for a replacement.
func (x ClientExecutor) Delete(ctx context.Context, res Resolved, live proto.Message) (err error) {
	id := ""
	if field, ok := liveIDField[res.Kind]; ok {
		if id, err = idOf(live, field); err != nil {
			return err
		}
	}
	p, e := res.ProjectID, res.EnvironmentID
	switch res.Kind {
	case KindEnvironment:
		err = x.Project.DeleteEnvironment(ctx, p, id)
	case KindApplication:
		err = x.Application.DeleteApplication(ctx, p, e, id)
	case KindFunction:
		err = x.Function.DeleteFunction(ctx, p, e, id)
	case KindJob:
		err = x.Application.DeleteJob(ctx, p, e, id)
	case KindVolume:
		err = x.Application.DeleteVolume(ctx, p, e, id)
	case KindDatabase:
		_, err = x.Database.DeleteDatabase(ctx, p, e, id)
	case KindKV:
		_, err = x.KV.DeleteKVStore(ctx, p, e, id)
	case KindTopic:
		_, err = x.PubSub.DeleteTopic(ctx, p, id)
	case KindSubscription:
		_, err = x.PubSub.DeleteSubscription(ctx, p, id)
	case KindBucket:
		_, err = x.Storage.DeleteBucket(ctx, p, res.Metadata.Name)
	case KindCustomDomain:
		_, err = x.Routing.DeleteCustomDomain(ctx, p, id)
	case KindSecret:
		_, err = x.Secret.DeleteSecret(ctx, p, id)
	default:
		err = fmt.Errorf("%s cannot be deleted for a replacement", res.Kind)
	}
	return err
}
