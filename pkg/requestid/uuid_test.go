package requestid

import "testing"

func TestUUID_IsTheSameForTheSamePartsOnly(t *testing.T) {
	a := UUID("task", "p", "u", "key")
	if a != UUID("task", "p", "u", "key") {
		t.Fatal("the same parts gave two ids")
	}
	if a == UUID("task", "p", "uk", "ey") {
		t.Fatal("moving a boundary between parts gave the same id")
	}
}
