package pagetoken

import (
	"encoding/base64"
	"errors"
	"testing"
	"time"
)

const testULID = "01ARZ3NDEKTSV4RRFFQ69G5FAV"

func TestEncodeDecodeRoundTrip(t *testing.T) {
	occurredAt := time.UnixMilli(1_700_000_000_123).UTC()

	token := Encode(occurredAt, testULID)
	gotTime, gotID, err := Decode(token, 0)

	if err != nil {
		t.Fatalf("Decode() error = %v, want nil", err)
	}
	if !gotTime.Equal(occurredAt) {
		t.Fatalf("Decode() time = %v, want %v", gotTime, occurredAt)
	}
	if gotID != testULID {
		t.Fatalf("Decode() id = %q, want %q", gotID, testULID)
	}
}

func TestDecodeEmptyTokenIsTheFirstPage(t *testing.T) {
	gotTime, gotID, err := Decode("", 0)

	if err != nil {
		t.Fatalf("Decode(\"\") error = %v, want nil", err)
	}
	if !gotTime.IsZero() || gotID != "" {
		t.Fatalf("Decode(\"\") = (%v, %q), want the zero value", gotTime, gotID)
	}
}

func TestDecodeRejects(t *testing.T) {
	rawToken := func(s string) string {
		return base64.RawURLEncoding.EncodeToString([]byte(s))
	}
	cases := map[string]string{
		"malformed base64":         "%%%not-a-token",
		"no id":                    rawToken("1700000000123"),
		"id is not a ULID":         rawToken("1700000000123.not-a-ulid"),
		"a signed time":            rawToken("+5." + testULID),
		"a zero-padded time":       rawToken("007." + testULID),
		"a negative time":          rawToken("-1." + testULID),
		"a time that is not int64": rawToken("9223372036854775808." + testULID),
	}
	for name, token := range cases {
		t.Run(name, func(t *testing.T) {
			if _, _, err := Decode(token, 0); !errors.Is(err, ErrInvalid) {
				t.Fatalf("Decode(%q) error = %v, want ErrInvalid", token, err)
			}
		})
	}
}

func TestDecodeEnforcesMaxMillisWhenPositive(t *testing.T) {
	const maxMillis = 10_413_791_999_999 // end of year 2299
	token := Encode(time.UnixMilli(maxMillis+1).UTC(), testULID)

	if _, _, err := Decode(token, maxMillis); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Decode() error = %v, want ErrInvalid", err)
	}
	if _, _, err := Decode(token, 0); err != nil {
		t.Fatalf("Decode() with no bound, error = %v, want nil", err)
	}
}

func TestNameRoundTrip(t *testing.T) {
	for _, name := range []string{"a", "my-app", "あいう", "with/slash"} {
		got, err := DecodeName(EncodeName(name))
		if err != nil || got != name {
			t.Errorf("DecodeName(EncodeName(%q)) = (%q, %v)", name, got, err)
		}
	}
}

func TestDecodeNameEmptyIsFirstPage(t *testing.T) {
	got, err := DecodeName("")
	if err != nil || got != "" {
		t.Fatalf("DecodeName(\"\") = (%q, %v), want (\"\", nil)", got, err)
	}
}

func TestDecodeNameRejectsMalformedToken(t *testing.T) {
	if _, err := DecodeName("!!!not base64!!!"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid", err)
	}
}
