package rbac

import (
	"errors"
	"fmt"
	"sort"
)

// CatalogEntry mirrors one row of the permissions table. Service is unused
// by the bitmask translation logic below (only permission_key <-> bit_index
// matters for that) but is carried through for callers that need to group
// permissions by their registering service (e.g. the /iam/roles permission
// picker, web-console-design.md 8章).
type CatalogEntry struct {
	Service       string
	PermissionKey string
	BitIndex      int
	Tier          Tier
}

// Catalog translates between permission_key strings (the only representation
// exposed outside pkg/rbac, per 9章) and bit_index/PermissionSet.
type Catalog struct {
	bitIndexByKey map[string]int
	keyByBitIndex map[int]string
	tierByKey     map[string]Tier
	// bitIndexesByService groups bit_index by the registering service, for
	// masking a service's permissions as a unit (ADR-0100).
	bitIndexesByService map[string][]int
	// serviceByKey is the registering service of each permission_key. It is not
	// the key's prefix: workloadobs registers "workloadobs.logs.read".
	serviceByKey map[string]string
}

// NewCatalog builds a Catalog from the given entries, rejecting a duplicate
// permission_key or bit_index (permissions.bit_index and
// (service, permission_key) are both UNIQUE per 5章).
func NewCatalog(entries []CatalogEntry) (Catalog, error) {
	bitIndexByKey := make(map[string]int, len(entries))
	keyByBitIndex := make(map[int]string, len(entries))
	tierByKey := make(map[string]Tier, len(entries))
	bitIndexesByService := make(map[string][]int)
	serviceByKey := make(map[string]string, len(entries))
	for _, e := range entries {
		if _, exists := bitIndexByKey[e.PermissionKey]; exists {
			return Catalog{}, fmt.Errorf("rbac: duplicate permission_key %q", e.PermissionKey)
		}
		if existingKey, exists := keyByBitIndex[e.BitIndex]; exists {
			return Catalog{}, fmt.Errorf("rbac: bit_index %d already used by permission_key %q", e.BitIndex, existingKey)
		}
		bitIndexByKey[e.PermissionKey] = e.BitIndex
		keyByBitIndex[e.BitIndex] = e.PermissionKey
		tierByKey[e.PermissionKey] = e.Tier
		bitIndexesByService[e.Service] = append(bitIndexesByService[e.Service], e.BitIndex)
		serviceByKey[e.PermissionKey] = e.Service
	}
	return Catalog{bitIndexByKey: bitIndexByKey, keyByBitIndex: keyByBitIndex, tierByKey: tierByKey, bitIndexesByService: bitIndexesByService, serviceByKey: serviceByKey}, nil
}

// ServiceOf returns the service that registered permissionKey, and false for a
// key the catalog does not know.
func (c Catalog) ServiceOf(permissionKey string) (string, bool) {
	service, ok := c.serviceByKey[permissionKey]
	return service, ok
}

// PermissionSetForServices returns the PermissionSet containing every
// permission registered by one of services. A service the catalog does not
// know contributes nothing.
func (c Catalog) PermissionSetForServices(services []string) PermissionSet {
	ps := NewPermissionSet()
	for _, service := range services {
		for _, bitIndex := range c.bitIndexesByService[service] {
			ps = ps.WithBit(bitIndex)
		}
	}
	return ps
}

// PermissionSetForTier returns the PermissionSet containing every
// permission_key in the catalog whose Tier is at or below maxTier
// (ADR-0029: Reader <= Writer <= Admin, so admin's set is a superset of
// writer's, which is a superset of reader's). A CatalogEntry with
// TierUnspecified is never included, regardless of maxTier - it should not
// occur once RegisterPermission always sets a tier, but this keeps a
// missing tier fail-closed (excluded) rather than silently granted.
func (c Catalog) PermissionSetForTier(maxTier Tier) PermissionSet {
	ps := NewPermissionSet()
	for key, tier := range c.tierByKey {
		if tier == TierUnspecified || tier > maxTier {
			continue
		}
		ps = ps.WithBit(c.bitIndexByKey[key])
	}
	return ps
}

// ErrUnknownPermissionKey is returned for a permission_key the Catalog does not
// have: the caller's input, not a failure of whoever evaluates it.
var ErrUnknownPermissionKey = errors.New("rbac: unknown permission_key")

// ToPermissionSet converts permission_key strings into a PermissionSet with
// the corresponding bits set. It returns an error if any key is unknown.
func (c Catalog) ToPermissionSet(permissionKeys []string) (PermissionSet, error) {
	ps := NewPermissionSet()
	for _, key := range permissionKeys {
		bitIndex, ok := c.bitIndexByKey[key]
		if !ok {
			return PermissionSet{}, fmt.Errorf("%w %q", ErrUnknownPermissionKey, key)
		}
		ps = ps.WithBit(bitIndex)
	}
	return ps, nil
}

// Allows reports whether ps grants permissionKey. It returns an error if
// permissionKey is unknown, so callers never need to reason about raw bits.
func (c Catalog) Allows(ps PermissionSet, permissionKey string) (bool, error) {
	bitIndex, ok := c.bitIndexByKey[permissionKey]
	if !ok {
		return false, fmt.Errorf("%w %q", ErrUnknownPermissionKey, permissionKey)
	}
	return ps.HasBit(bitIndex), nil
}

// Keys returns the sorted permission_keys granted by ps (used for
// IamAuthzService.ListEffectivePermissions).
func (c Catalog) Keys(ps PermissionSet) []string {
	var keys []string
	for bitIndex, key := range c.keyByBitIndex {
		if ps.HasBit(bitIndex) {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	return keys
}
