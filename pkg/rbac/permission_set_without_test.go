package rbac_test

import (
	"testing"

	"github.com/lon9/minerva/pkg/rbac"
)

func TestPermissionSet_WithoutRemovesOnlyTheBitsSetInTheOther(t *testing.T) {
	// Arrange
	ps := rbac.NewPermissionSet().WithBit(0).WithBit(3).WithBit(9)
	other := rbac.NewPermissionSet().WithBit(3).WithBit(20)

	// Act
	got := ps.Without(other)

	// Assert: bit 20 was never in ps, so it must not appear; bits 0 and 9 stay.
	if !got.HasBit(0) || !got.HasBit(9) {
		t.Errorf("Without dropped a bit that other does not contain: %v", got.Bytes())
	}
	if got.HasBit(3) {
		t.Errorf("Without kept bit 3 although other contains it")
	}
	if got.HasBit(20) {
		t.Errorf("Without introduced bit 20 from other")
	}
}

func TestPermissionSet_WithoutAnEmptySetChangesNothing(t *testing.T) {
	// Arrange
	ps := rbac.NewPermissionSet().WithBit(1).WithBit(12)

	// Act
	got := ps.Without(rbac.NewPermissionSet())

	// Assert
	if !got.HasBit(1) || !got.HasBit(12) {
		t.Errorf("Without(empty) changed the set: %v", got.Bytes())
	}
}

func TestPermissionSet_WithoutDoesNotMutateOperands(t *testing.T) {
	// Arrange
	ps := rbac.NewPermissionSet().WithBit(1)
	other := rbac.NewPermissionSet().WithBit(1)

	// Act
	_ = ps.Without(other)

	// Assert
	if !ps.HasBit(1) || !other.HasBit(1) {
		t.Errorf("Without mutated an operand")
	}
}
