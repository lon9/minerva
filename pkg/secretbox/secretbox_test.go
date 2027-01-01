package secretbox

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	"github.com/lon9/minerva/pkg/secretref"
)

func newKey(t *testing.T) []byte {
	t.Helper()
	k := make([]byte, KeySize)
	if _, err := rand.Read(k); err != nil {
		t.Fatal(err)
	}
	return k
}

func TestSealOpen_RoundTrip(t *testing.T) {
	kr, err := NewKeyring("k1", map[string][]byte{"k1": newKey(t)})
	if err != nil {
		t.Fatal(err)
	}

	sealed, err := kr.Seal([]byte("client-secret"), testAAD)
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	got, err := kr.Open(sealed, testAAD)

	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if string(got) != "client-secret" {
		t.Fatalf("got %q", got)
	}
	if sealed.KeyID != "k1" || len(sealed.Nonce) == 0 || bytes.Contains(sealed.Ciphertext, []byte("client-secret")) {
		t.Fatalf("unexpected sealed value: %+v", sealed)
	}
}

func TestSeal_UsesFreshNonceEachTime(t *testing.T) {
	kr, _ := NewKeyring("k1", map[string][]byte{"k1": newKey(t)})

	a, _ := kr.Seal([]byte("same"), testAAD)
	b, _ := kr.Seal([]byte("same"), testAAD)

	if bytes.Equal(a.Nonce, b.Nonce) || bytes.Equal(a.Ciphertext, b.Ciphertext) {
		t.Fatal("nonce or ciphertext reused")
	}
}

func TestOpen_DetectsTampering(t *testing.T) {
	kr, _ := NewKeyring("k1", map[string][]byte{"k1": newKey(t)})
	sealed, _ := kr.Seal([]byte("client-secret"), testAAD)
	sealed.Ciphertext[0] ^= 0xff

	_, err := kr.Open(sealed, testAAD)

	if !errors.Is(err, ErrDecrypt) {
		t.Fatalf("got %v, want ErrDecrypt", err)
	}
}

func TestOpen_SucceedsWithOldGenerationAfterRotation(t *testing.T) {
	old := newKey(t)
	krOld, _ := NewKeyring("k1", map[string][]byte{"k1": old})
	sealed, _ := krOld.Seal([]byte("v"), testAAD)
	krNew, _ := NewKeyring("k2", map[string][]byte{"k1": old, "k2": newKey(t)})

	got, err := krNew.Open(sealed, testAAD)
	if err != nil || string(got) != "v" {
		t.Fatalf("old generation: got %q, %v", got, err)
	}
	resealed, _ := krNew.Seal(got, testAAD)
	if resealed.KeyID != "k2" {
		t.Fatalf("Seal should use the active key, got %q", resealed.KeyID)
	}
}

func TestOpen_FailsWhenKeyGenerationMissingOrWrong(t *testing.T) {
	kr1, _ := NewKeyring("k1", map[string][]byte{"k1": newKey(t)})
	sealed, _ := kr1.Seal([]byte("v"), testAAD)

	krMissing, _ := NewKeyring("k2", map[string][]byte{"k2": newKey(t)})
	if _, err := krMissing.Open(sealed, testAAD); !errors.Is(err, ErrUnknownKey) {
		t.Errorf("missing key: got %v, want ErrUnknownKey", err)
	}

	krWrong, _ := NewKeyring("k1", map[string][]byte{"k1": newKey(t)})
	if _, err := krWrong.Open(sealed, testAAD); !errors.Is(err, ErrDecrypt) {
		t.Errorf("wrong key: got %v, want ErrDecrypt", err)
	}
}

func TestNewKeyring_Validation(t *testing.T) {
	good := newKey(t)
	cases := map[string]struct {
		active string
		keys   map[string][]byte
	}{
		"no keys":            {"k1", nil},
		"active not present": {"k2", map[string][]byte{"k1": good}},
		"short key":          {"k1", map[string][]byte{"k1": good[:16]}},
		"empty id":           {"", map[string][]byte{"": good}},
	}
	for name, c := range cases {
		if _, err := NewKeyring(c.active, c.keys); err == nil {
			t.Errorf("%s: want error", name)
		}
	}
}

func TestLoadKeyring_ResolvesRefsAndFirstIsActive(t *testing.T) {
	k1 := base64.StdEncoding.EncodeToString(newKey(t))
	k2 := base64.StdEncoding.EncodeToString(newKey(t))
	t.Setenv("SB_KEY_1", k1)
	t.Setenv("SB_KEY_2", k2)

	kr, err := LoadKeyring(context.Background(), secretref.NewResolver(), "k2=env:SB_KEY_2, k1=env:SB_KEY_1")

	if err != nil {
		t.Fatalf("LoadKeyring: %v", err)
	}
	sealed, _ := kr.Seal([]byte("x"), testAAD)
	if sealed.KeyID != "k2" {
		t.Fatalf("active = %q, want k2 (first entry)", sealed.KeyID)
	}
}

func TestLoadKeyring_RejectsBadSpecsWithoutLeakingKeys(t *testing.T) {
	t.Setenv("SB_BAD_KEY", "not-base64-super-secret-value!!")
	r := secretref.NewResolver()

	for _, spec := range []string{"", "k1", "k1=env:SB_UNSET", "k1=env:SB_BAD_KEY", "k1=env:SB_BAD_KEY,k1=env:SB_BAD_KEY"} {
		_, err := LoadKeyring(context.Background(), r, spec)
		if err == nil {
			t.Errorf("spec %q: want error", spec)
			continue
		}
		if strings.Contains(err.Error(), "super-secret") {
			t.Errorf("spec %q: error leaks key material: %v", spec, err)
		}
	}
}

var testAAD = []byte("test/row-1")

func TestOpen_FailsWhenAADDiffers(t *testing.T) {
	// Arrange
	kr, _ := NewKeyring("k1", map[string][]byte{"k1": newKey(t)})
	sealed, _ := kr.Seal([]byte("v"), []byte("idp/provider-a"))

	// Act
	_, err := kr.Open(sealed, []byte("idp/provider-b"))

	// Assert
	if !errors.Is(err, ErrDecrypt) {
		t.Fatalf("got %v, want ErrDecrypt", err)
	}
}

func TestOpen_FailsWhenAADIsOmitted(t *testing.T) {
	kr, _ := NewKeyring("k1", map[string][]byte{"k1": newKey(t)})
	sealed, _ := kr.Seal([]byte("v"), []byte("idp/provider-a"))

	if _, err := kr.Open(sealed, nil); !errors.Is(err, ErrDecrypt) {
		t.Fatalf("got %v, want ErrDecrypt", err)
	}
}

func TestOpen_AADCannotBeConfusedWithKeyID(t *testing.T) {
	// keyID||0x00||aad must not let ("k1","a\x00b") collide with a shifted split.
	k := newKey(t)
	kr, _ := NewKeyring("k1", map[string][]byte{"k1": k})
	sealed, _ := kr.Seal([]byte("v"), []byte("a"))

	if _, err := kr.Open(sealed, []byte("a\x00")); !errors.Is(err, ErrDecrypt) {
		t.Fatalf("got %v, want ErrDecrypt", err)
	}
}
