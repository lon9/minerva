// Package rbac implements minerva's bitmask-based RBAC core logic.
// It has no external dependencies (DB/Valkey/gRPC) so that it stays a pure,
// easily testable building block for the IAM Admin/Authz services.
package rbac

// PermissionSet is an immutable bitmask of granted permissions, keyed by
// bit_index. It mirrors the roles.permission_bitmask BYTEA column and never
// leaves pkg/rbac in this form (callers translate to/from permission_key
// strings via Catalog).
type PermissionSet struct {
	bits []byte
}

// NewPermissionSet returns an empty PermissionSet.
func NewPermissionSet() PermissionSet {
	return PermissionSet{}
}

// PermissionSetFromBytes reconstructs a PermissionSet from its BYTEA
// representation (e.g. as loaded from roles.permission_bitmask).
func PermissionSetFromBytes(b []byte) PermissionSet {
	return PermissionSet{bits: append([]byte(nil), b...)}
}

// WithBit returns a new PermissionSet with bitIndex set, leaving the
// receiver unchanged.
func (ps PermissionSet) WithBit(bitIndex int) PermissionSet {
	byteIndex := bitIndex / 8
	next := make([]byte, max(len(ps.bits), byteIndex+1))
	copy(next, ps.bits)
	next[byteIndex] |= 1 << uint(bitIndex%8)
	return PermissionSet{bits: next}
}

// HasBit reports whether bitIndex is set.
func (ps PermissionSet) HasBit(bitIndex int) bool {
	byteIndex := bitIndex / 8
	if byteIndex >= len(ps.bits) {
		return false
	}
	return ps.bits[byteIndex]&(1<<uint(bitIndex%8)) != 0
}

// Or returns a new PermissionSet containing the union of ps and other,
// leaving both operands unchanged.
func (ps PermissionSet) Or(other PermissionSet) PermissionSet {
	next := make([]byte, max(len(ps.bits), len(other.bits)))
	copy(next, ps.bits)
	for i, b := range other.bits {
		next[i] |= b
	}
	return PermissionSet{bits: next}
}

// And returns a new PermissionSet containing only the bits set in both ps and
// other, leaving both operands unchanged.
func (ps PermissionSet) And(other PermissionSet) PermissionSet {
	next := make([]byte, min(len(ps.bits), len(other.bits)))
	for i := range next {
		next[i] = ps.bits[i] & other.bits[i]
	}
	return PermissionSet{bits: next}
}

// Without returns a new PermissionSet containing the bits set in ps but not in
// other, leaving both operands unchanged.
func (ps PermissionSet) Without(other PermissionSet) PermissionSet {
	next := append([]byte(nil), ps.bits...)
	for i := range next {
		if i < len(other.bits) {
			next[i] &^= other.bits[i]
		}
	}
	return PermissionSet{bits: next}
}

// Bytes returns a copy of the underlying BYTEA representation.
func (ps PermissionSet) Bytes() []byte {
	return append([]byte(nil), ps.bits...)
}

// IsEmpty reports whether ps has no bit set at all - true for a freshly
// migration-seeded basic role's default `permission_bitmask BYTEA NOT NULL
// DEFAULT ”` column value, before any permission has ever been registered
// against it.
func (ps PermissionSet) IsEmpty() bool {
	for _, b := range ps.bits {
		if b != 0 {
			return false
		}
	}
	return true
}
