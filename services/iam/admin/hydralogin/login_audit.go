package hydralogin

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/time/rate"

	"github.com/lon9/minerva/pkg/auditlog"
)

// Audit action names for the login flow (audit-log-design.md 1.1節). Logins do
// not belong to a Project, so they are recorded under the platform scope (the
// internal Project) and read back by an Operator through AuditPlatformAdminService.
const (
	AuditActionLogin     = "iam.users.login"
	AuditActionProvision = "iam.users.provision"

	auditResourceUser = "user"

	// AnonymousActorID is the actor of a login that failed before it was known who
	// was logging in. It is a fixed value, not anything the caller supplied, and
	// cannot collide with a User's UUID.
	AnonymousActorID = "anonymous"

	// The reason on a failed login: a closed set, so a caller cannot put text of
	// its own into the trail.
	reasonIdentityProviderRejected = "identity_provider_rejected"
	reasonUserResolutionFailed     = "user_resolution_failed"
	reasonLoginAcceptFailed        = "login_accept_failed"
	reasonUserDeactivated          = "user_deactivated"
	reasonInvalidLoginState        = "invalid_login_state"

	// unknownProvider is the provider of a failure that happened before the
	// login-state cookie could be trusted to name one.
	unknownProvider = "unknown"
)

// The default budget for failed-login events, per process. Anyone who can reach
// /iam/login/callback can fail a login at will, so failures cannot be recorded
// without bound; a successful login needs a valid IdP account and is never
// limited (audit-log-design.md 7章: "ログイン失敗はレート制限で上限を持たせる").
const (
	DefaultFailureEventsPerSecond = 2.0
	DefaultFailureBurst           = 20
)

// LoginAuditOptions tunes a LoginAudit. The zero value is the default.
type LoginAuditOptions struct {
	// FailureEventsPerSecond is the sustained rate at which failed logins are
	// recorded. Zero or less means DefaultFailureEventsPerSecond.
	FailureEventsPerSecond float64
	// FailureBurst is how many failed logins may be recorded at once. Zero or less
	// means DefaultFailureBurst.
	FailureBurst int
	// Now is the clock; time.Now when nil.
	Now func() time.Time
}

// LoginAudit records what CallbackHandler does (audit-log-design.md 1.1節): who
// logged in, who was JIT-provisioned, and which attempts failed. Recording never
// changes the response: auditlog.Recorder.Record neither blocks nor fails.
//
// A nil *LoginAudit records nothing, so a CallbackHandler without one behaves as
// it did before audit existed.
type LoginAudit struct {
	recorder  auditlog.Recorder
	projectID string
	limiter   *rate.Limiter
	now       func() time.Time

	// suppressed counts the failures the limiter dropped since the last one it
	// let through; that one reports the count, so the trail says a burst was cut
	// short rather than silently looking quieter than it was.
	suppressed atomic.Int64
}

// NewLoginAudit returns a LoginAudit that records under projectID, the platform
// scope's fixed internal Project ID.
func NewLoginAudit(recorder auditlog.Recorder, projectID string, opts LoginAuditOptions) (*LoginAudit, error) {
	if recorder == nil {
		return nil, errors.New("hydralogin: login audit needs a recorder")
	}
	if !auditlog.ValidProjectID(projectID) {
		return nil, errors.New("hydralogin: login audit needs the internal project's UUID as its scope")
	}
	perSecond := opts.FailureEventsPerSecond
	if perSecond <= 0 {
		perSecond = DefaultFailureEventsPerSecond
	}
	burst := opts.FailureBurst
	if burst <= 0 {
		burst = DefaultFailureBurst
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	return &LoginAudit{
		recorder:  recorder,
		projectID: strings.ToLower(projectID),
		limiter:   rate.NewLimiter(rate.Limit(perSecond), burst),
		now:       now,
	}, nil
}

// loggedIn records a completed login of userID.
func (a *LoginAudit) loggedIn(ctx context.Context, provider, userID string) {
	if a == nil {
		return
	}
	a.record(ctx, AuditActionLogin, auditlog.OutcomeSuccess, userID, providerMetadata(provider, nil))
}

// provisioned records that userID was created by this login (the JIT
// provisioning of design doc 3). The User is the actor: nobody else acted.
func (a *LoginAudit) provisioned(ctx context.Context, provider, userID string) {
	if a == nil {
		return
	}
	a.record(ctx, AuditActionProvision, auditlog.OutcomeSuccess, userID, providerMetadata(provider, nil))
}

// failed records a login that did not complete. actorID is the User once known,
// AnonymousActorID before. Failures share one budget; over it, the event is
// dropped and counted.
func (a *LoginAudit) failed(ctx context.Context, provider string, outcome auditlog.Outcome, actorID, reason string) {
	if a == nil {
		return
	}
	if !a.limiter.AllowN(a.now(), 1) {
		a.suppressed.Add(1)
		return
	}
	extra := map[string]any{"reason": reason}
	if n := a.suppressed.Swap(0); n > 0 {
		extra["suppressed_before"] = n
	}
	a.record(ctx, AuditActionLogin, outcome, actorID, providerMetadata(provider, extra))
}

func (a *LoginAudit) record(ctx context.Context, action string, outcome auditlog.Outcome, actorID, metadata string) {
	e := auditlog.Event{
		ProjectID: a.projectID,
		ActorType: auditlog.ActorUser,
		ActorID:   actorID,
		Action:    action,
		Outcome:   outcome,
		Metadata:  metadata,
	}
	if actorID != AnonymousActorID {
		e.ResourceType = auditResourceUser
		e.ResourceID = actorID
	}
	a.recorder.Record(ctx, e)
}

// providerMetadata is the metadata every login event carries: the identity
// provider, and never the subject, email, code or state (personal data or
// caller-supplied text the trail has no use for).
func providerMetadata(provider string, extra map[string]any) string {
	fields := map[string]any{"provider": provider}
	maps.Copy(fields, extra)
	b, err := json.Marshal(fields)
	if err != nil {
		return ""
	}
	return string(b)
}
