package rbac_test

import (
	"testing"

	"github.com/lon9/minerva/pkg/rbac"
)

func TestNewPermissionSet_isEmpty(t *testing.T) {
	// Arrange & Act
	ps := rbac.NewPermissionSet()

	// Assert
	for _, bit := range []int{0, 1, 7, 8, 100} {
		if ps.HasBit(bit) {
			t.Fatalf("expected empty PermissionSet to not have bit %d", bit)
		}
	}
}

func TestPermissionSet_WithBit_setsOnlyTheGivenBit(t *testing.T) {
	// Arrange
	ps := rbac.NewPermissionSet()

	// Act
	got := ps.WithBit(3)

	// Assert
	if !got.HasBit(3) {
		t.Fatalf("expected bit 3 to be set")
	}
	for _, bit := range []int{0, 1, 2, 4, 5} {
		if got.HasBit(bit) {
			t.Fatalf("expected bit %d to remain unset", bit)
		}
	}
}

func TestPermissionSet_WithBit_doesNotMutateReceiver(t *testing.T) {
	// Arrange
	original := rbac.NewPermissionSet()

	// Act
	_ = original.WithBit(5)

	// Assert
	if original.HasBit(5) {
		t.Fatalf("expected original PermissionSet to be unchanged (immutability violated)")
	}
}

func TestPermissionSet_WithBit_acrossByteBoundary(t *testing.T) {
	// Arrange
	ps := rbac.NewPermissionSet()

	// Act: bit 20 requires a 3rd byte (bits 0-7 byte0, 8-15 byte1, 16-23 byte2)
	got := ps.WithBit(20)

	// Assert
	if !got.HasBit(20) {
		t.Fatalf("expected bit 20 to be set")
	}
	if got.HasBit(19) || got.HasBit(21) {
		t.Fatalf("expected neighboring bits to remain unset")
	}
}

func TestPermissionSet_Or_unionsDisjointBits(t *testing.T) {
	// Arrange
	a := rbac.NewPermissionSet().WithBit(1)
	b := rbac.NewPermissionSet().WithBit(9)

	// Act
	got := a.Or(b)

	// Assert
	if !got.HasBit(1) || !got.HasBit(9) {
		t.Fatalf("expected union to contain both bit 1 and bit 9")
	}
}

func TestPermissionSet_Or_withDifferentByteLengths(t *testing.T) {
	// Arrange: a spans 1 byte, b spans 3 bytes
	a := rbac.NewPermissionSet().WithBit(2)
	b := rbac.NewPermissionSet().WithBit(23)

	// Act
	got := a.Or(b)

	// Assert
	if !got.HasBit(2) || !got.HasBit(23) {
		t.Fatalf("expected union across different byte lengths to preserve both bits")
	}
}

func TestPermissionSet_Or_overlappingBitsStaySet(t *testing.T) {
	// Arrange
	a := rbac.NewPermissionSet().WithBit(4).WithBit(6)
	b := rbac.NewPermissionSet().WithBit(6).WithBit(8)

	// Act
	got := a.Or(b)

	// Assert
	for _, bit := range []int{4, 6, 8} {
		if !got.HasBit(bit) {
			t.Fatalf("expected bit %d to be set in union", bit)
		}
	}
}

func TestPermissionSet_Or_doesNotMutateOperands(t *testing.T) {
	// Arrange
	a := rbac.NewPermissionSet().WithBit(1)
	b := rbac.NewPermissionSet().WithBit(2)

	// Act
	_ = a.Or(b)

	// Assert
	if a.HasBit(2) {
		t.Fatalf("expected a to remain unchanged after Or")
	}
	if b.HasBit(1) {
		t.Fatalf("expected b to remain unchanged after Or")
	}
}

func TestPermissionSet_BytesAndFromBytes_roundTrip(t *testing.T) {
	// Arrange
	original := rbac.NewPermissionSet().WithBit(0).WithBit(15)

	// Act
	restored := rbac.PermissionSetFromBytes(original.Bytes())

	// Assert
	if !restored.HasBit(0) || !restored.HasBit(15) {
		t.Fatalf("expected round-tripped PermissionSet to preserve bits")
	}
}

func TestPermissionSet_Bytes_returnsCopyNotInternalSlice(t *testing.T) {
	// Arrange
	ps := rbac.NewPermissionSet().WithBit(0)

	// Act
	b := ps.Bytes()
	b[0] = 0xFF

	// Assert
	if !ps.HasBit(0) || ps.HasBit(1) {
		t.Fatalf("expected mutating the returned byte slice to not affect the PermissionSet")
	}
}

func TestPermissionSet_IsEmpty_trueForZeroValue(t *testing.T) {
	// Arrange
	ps := rbac.NewPermissionSet()

	// Act & Assert
	if !ps.IsEmpty() {
		t.Fatalf("expected zero-value PermissionSet to be empty")
	}
}

func TestPermissionSet_IsEmpty_trueForBytesFromEmptyBytea(t *testing.T) {
	// Arrange: mirrors a migration-seeded role's default `permission_bitmask
	// BYTEA NOT NULL DEFAULT ''` column value.
	ps := rbac.PermissionSetFromBytes([]byte{})

	// Act & Assert
	if !ps.IsEmpty() {
		t.Fatalf("expected PermissionSet built from an empty byte slice to be empty")
	}
}

func TestPermissionSet_IsEmpty_falseOnceABitIsSet(t *testing.T) {
	// Arrange
	ps := rbac.NewPermissionSet().WithBit(3)

	// Act & Assert
	if ps.IsEmpty() {
		t.Fatalf("expected PermissionSet with a set bit to not be empty")
	}
}

func TestPermissionSet_AndKeepsOnlyBitsSetInBothOperands(t *testing.T) {
	// Arrange
	a := rbac.NewPermissionSet().WithBit(0).WithBit(1).WithBit(9)
	b := rbac.NewPermissionSet().WithBit(1).WithBit(9).WithBit(12)

	// Act
	got := a.And(b)

	// Assert
	for bit, want := range map[int]bool{0: false, 1: true, 9: true, 12: false} {
		if got.HasBit(bit) != want {
			t.Errorf("bit %d = %v, want %v", bit, got.HasBit(bit), want)
		}
	}
	if !a.HasBit(0) || !b.HasBit(12) {
		t.Error("And mutated an operand")
	}
}

func TestPermissionSet_AndWithAnEmptySetIsEmpty(t *testing.T) {
	if !rbac.NewPermissionSet().WithBit(3).And(rbac.NewPermissionSet()).IsEmpty() {
		t.Fatal("And with an empty set is not empty")
	}
}
