package rbac

// Tier classifies a permission_key by which basic roles should carry it
// (ADR-0029): Reader-tier keys go to reader/writer/admin, Writer-tier keys
// go to writer/admin, Admin-tier keys go to admin only. The ordering below
// (Reader < Writer < Admin) is load-bearing - Catalog.PermissionSetForTier
// includes every entry whose Tier is <= the requested tier, so a basic
// role's permission set is always the cumulative union of every tier at or
// below it.
type Tier int

const (
	// TierUnspecified marks a CatalogEntry with no assigned tier (should not
	// occur once every permission_key is registered through RegisterPermission,
	// but PermissionSetForTier excludes it defensively rather than treating
	// zero-value as the lowest real tier).
	TierUnspecified Tier = iota
	TierReader
	TierWriter
	TierAdmin
)

// String renders Tier as the lowercase name RegisterPermission's RPC and the
// permissions.tier column use ("reader"/"writer"/"admin").
func (t Tier) String() string {
	switch t {
	case TierReader:
		return "reader"
	case TierWriter:
		return "writer"
	case TierAdmin:
		return "admin"
	default:
		return ""
	}
}

// ParseTier converts a permissions.tier column value (or RPC wire string)
// back into a Tier. It returns TierUnspecified, false for anything else, so
// callers can distinguish "no tier" from a typo rather than silently
// defaulting.
func ParseTier(s string) (Tier, bool) {
	switch s {
	case "reader":
		return TierReader, true
	case "writer":
		return TierWriter, true
	case "admin":
		return TierAdmin, true
	default:
		return TierUnspecified, false
	}
}

// PermissionSpec is the declarative shape a service uses to describe one of
// its own permission_keys (ADR-0029): the key itself and the tier it should
// be granted at. Services expose a []PermissionSpec (conventionally named
// PermissionSpecs in services/<svc>/permissions.go) that their
// ServiceOperatorService.DescribeCatalog implementation returns verbatim, so
// IAM never needs to import the service's Go package to learn its catalog.
type PermissionSpec struct {
	Key  string
	Tier Tier
}

// PredefinedRoleSpec is the declarative shape a service uses to describe one
// of its own predefined roles (design doc 4/9): a curated permission_key
// bundle, unrelated to the tier-based basic-role derivation above.
type PredefinedRoleSpec struct {
	Name           string
	PermissionKeys []string
}

// PermissionSpecsAtTier declares every key in keys at the given tier, in
// order. Services use it to build their PermissionSpecs from per-tier key
// lists.
func PermissionSpecsAtTier(keys []string, tier Tier) []PermissionSpec {
	specs := make([]PermissionSpec, len(keys))
	for i, key := range keys {
		specs[i] = PermissionSpec{Key: key, Tier: tier}
	}
	return specs
}
