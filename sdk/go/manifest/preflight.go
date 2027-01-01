package manifest

import (
	"context"
	"fmt"
	"slices"

	"google.golang.org/protobuf/proto"

	configv1 "github.com/lon9/minerva/proto/paas/config/v1"
	secretv1 "github.com/lon9/minerva/proto/paas/secret/v1"
)

// kindService names the Control Plane service that holds each kind. An
// Environment belongs to the Project service, which is always on.
var kindService = map[Kind]string{
	KindApplication: "application", KindFunction: "function", KindJob: "application",
	KindVolume: "application", KindDatabase: "database", KindKV: "kv", KindTopic: "pubsub",
	KindSubscription: "pubsub", KindBucket: "storage", KindCustomDomain: "routing",
	KindConfig: "config", KindSecret: "secret",
}

// ServicesFor lists, in name order, the services applying rs calls. Some of
// them may be always on; the caller compares with what a Project can enable.
func ServicesFor(rs []Resolved) []string {
	need := map[string]bool{}
	for _, r := range rs {
		if s := kindService[r.Kind]; s != "" {
			need[s] = true
		}
		if r.Release != nil {
			need["build"], need["release"] = true, true
		}
		cfg, ok := r.Spec.(*configv1.CreateConfigRevisionRequest)
		if !ok {
			continue
		}
		if len(cfg.GetSecretRefs()) > 0 {
			need["secret"] = true
		}
		if len(cfg.GetKvRefs()) > 0 {
			need["kv"] = true
		}
		if len(cfg.GetDatabaseRefs()) > 0 {
			need["database"] = true
		}
	}
	out := make([]string, 0, len(need))
	for s := range need {
		out = append(out, s)
	}
	slices.Sort(out)
	return out
}

// SecretVersionFinder is implemented by a Finder that can read the versions of
// a Secret (their states, never their values).
type SecretVersionFinder interface {
	SecretVersions(ctx context.Context, projectID, secretID string) ([]*secretv1.SecretVersion, error)
}

// SecretVersions implements SecretVersionFinder.
func (f ClientFinder) SecretVersions(ctx context.Context, projectID, secretID string) ([]*secretv1.SecretVersion, error) {
	return collect(f.Secret.ListSecretVersions(ctx, projectID, secretID))
}

// MissingSecretVersion is a version a Config copies that cannot be read yet.
type MissingSecretVersion struct {
	Secret  string
	Version int32
	// Exists reports whether the Secret itself exists.
	Exists bool
	// NextVersion is the number the next value added to the Secret gets. Adding
	// a value satisfies the reference only when it equals Version.
	NextVersion int32
}

// MissingSecretVersions lists the Secret versions that the Configs p would
// write refer to and that are not there, each once.
func MissingSecretVersions(ctx context.Context, f Finder, p Plan) ([]MissingSecretVersion, error) {
	declared := map[string]proto.Message{}
	for _, e := range p.Entries {
		if e.Resolved.Kind == KindSecret && e.Live != nil {
			declared[e.Resolved.Metadata.Name] = e.Live
		}
	}
	var out []MissingSecretVersion
	seen := map[string]bool{}
	for _, e := range p.Entries {
		cfg, ok := e.Resolved.Spec.(*configv1.CreateConfigRevisionRequest)
		if !ok || e.Change.Action == ActionNone {
			continue
		}
		for _, ref := range cfg.GetSecretRefs() {
			key := fmt.Sprintf("%s/%d", ref.GetSecret(), ref.GetVersion())
			if seen[key] {
				continue
			}
			seen[key] = true
			live := declared[ref.GetSecret()]
			if live == nil {
				var err error
				if live, err = f.Find(ctx, refProbe(e.Resolved, KindSecret, ref.GetSecret()), nil); err != nil {
					return nil, fmt.Errorf("secret %q: %w", ref.GetSecret(), err)
				}
			}
			missing, err := missingVersion(ctx, f, e.Resolved.ProjectID, live, ref)
			if err != nil {
				return nil, fmt.Errorf("secret %q: %w", ref.GetSecret(), err)
			}
			if missing != nil {
				out = append(out, *missing)
			}
		}
	}
	return out, nil
}

func missingVersion(ctx context.Context, f Finder, projectID string, live proto.Message, ref *configv1.SecretRef) (*MissingSecretVersion, error) {
	missing := &MissingSecretVersion{Secret: ref.GetSecret(), Version: ref.GetVersion(), NextVersion: 1}
	secret, ok := live.(*secretv1.Secret)
	if !ok || secret == nil {
		return missing, nil
	}
	vf, ok := f.(SecretVersionFinder)
	if !ok {
		return nil, fmt.Errorf("the finder cannot read secret versions")
	}
	versions, err := vf.SecretVersions(ctx, projectID, secret.GetSecretId())
	if err != nil {
		return nil, fmt.Errorf("list versions: %w", err)
	}
	missing.Exists = true
	for _, v := range versions {
		if v.GetVersion() == ref.GetVersion() && v.GetState() == secretv1.SecretVersionState_SECRET_VERSION_STATE_ENABLED {
			return nil, nil
		}
		missing.NextVersion = max(missing.NextVersion, v.GetVersion()+1)
	}
	return missing, nil
}
