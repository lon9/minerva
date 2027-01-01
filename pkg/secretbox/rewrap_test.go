package secretbox

import (
	"context"
	"errors"
	"testing"
)

func rewrapKeyrings(t *testing.T) (oldKr, newKr *Keyring) {
	t.Helper()
	k1, k2 := newKey(t), newKey(t)
	oldKr, _ = NewKeyring("k1", map[string][]byte{"k1": k1})
	newKr, _ = NewKeyring("k2", map[string][]byte{"k1": k1, "k2": k2})
	return oldKr, newKr
}

func sealFor(t *testing.T, kr *Keyring, id, plaintext string) RewrapItem {
	t.Helper()
	aad := []byte("test/" + id)
	s, err := kr.Seal([]byte(plaintext), aad)
	if err != nil {
		t.Fatal(err)
	}
	return RewrapItem{ID: id, AAD: aad, Sealed: s}
}

func TestRewrap_MovesRowsToActiveKeyAndCountsOutcomes(t *testing.T) {
	// Arrange
	oldKr, newKr := rewrapKeyrings(t)
	items := []RewrapItem{
		sealFor(t, oldKr, "a", "secret-a"),
		sealFor(t, newKr, "b", "secret-b"),
		sealFor(t, oldKr, "c", "secret-c"),
	}
	swapped := map[string]Sealed{}
	swap := func(_ context.Context, it RewrapItem, next Sealed) (bool, error) {
		if it.ID == "c" {
			return false, nil
		}
		swapped[it.ID] = next
		return true, nil
	}

	// Act
	res, err := Rewrap(context.Background(), newKr, items, swap)

	// Assert
	if err != nil {
		t.Fatalf("Rewrap: %v", err)
	}
	if res != (RewrapResult{Rewrapped: 1, AlreadyCurrent: 1, Skipped: 1}) {
		t.Fatalf("result = %+v", res)
	}
	got, err := newKr.Open(swapped["a"], []byte("test/a"))
	if err != nil || string(got) != "secret-a" || swapped["a"].KeyID != "k2" {
		t.Fatalf("rewrapped value = %q key=%q err=%v", got, swapped["a"].KeyID, err)
	}
}

func TestRewrap_UnopenableRowIsReportedButOthersContinue(t *testing.T) {
	// Arrange
	oldKr, newKr := rewrapKeyrings(t)
	bad := sealFor(t, oldKr, "bad", "x")
	bad.AAD = []byte("test/other") // AAD mismatch: cannot be opened
	items := []RewrapItem{bad, sealFor(t, oldKr, "ok", "y")}
	var swappedIDs []string
	swap := func(_ context.Context, it RewrapItem, _ Sealed) (bool, error) {
		swappedIDs = append(swappedIDs, it.ID)
		return true, nil
	}

	// Act
	res, err := Rewrap(context.Background(), newKr, items, swap)

	// Assert
	if err == nil {
		t.Fatal("expected error for unopenable row")
	}
	if res.Rewrapped != 1 || len(swappedIDs) != 1 || swappedIDs[0] != "ok" {
		t.Fatalf("res=%+v swapped=%v", res, swappedIDs)
	}
}

func TestRewrap_SwapErrorStopsTheRun(t *testing.T) {
	// Arrange
	oldKr, newKr := rewrapKeyrings(t)
	items := []RewrapItem{sealFor(t, oldKr, "a", "x"), sealFor(t, oldKr, "b", "y")}
	boom := errors.New("db down")
	calls := 0
	swap := func(context.Context, RewrapItem, Sealed) (bool, error) {
		calls++
		return false, boom
	}

	// Act
	_, err := Rewrap(context.Background(), newKr, items, swap)

	// Assert
	if !errors.Is(err, boom) || calls != 1 {
		t.Fatalf("err=%v calls=%d", err, calls)
	}
}
