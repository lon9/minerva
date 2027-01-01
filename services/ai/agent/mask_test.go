package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/lon9/minerva/pkg/llm"
)

func TestMasker_masksEachCategory(t *testing.T) {
	cases := []struct {
		name     string
		in       string
		category MaskCategory
		secret   string
	}{
		{"private key", "x\n-----BEGIN RSA PRIVATE KEY-----\nMIIEabc\n-----END RSA PRIVATE KEY-----\ny", MaskPrivateKey, "MIIEabc"},
		{"jwt", "token eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0In0.c2lnbmF0dXJl end", MaskToken, "eyJhbGciOiJIUzI1NiJ9"},
		{"bearer", "Authorization: Bearer abcDEF123456789xyz", MaskToken, "abcDEF123456789xyz"},
		{"aws key", "id=AKIAIOSFODNN7EXAMPLE", MaskKey, "AKIAIOSFODNN7EXAMPLE"},
		{"api key prefix", "key sk-ant-api03-abcdefghijklmnop1234", MaskKey, "sk-ant-api03-abcdefghijklmnop1234"},
		{"password assignment", `DB_PASSWORD="hunter2hunter2"`, MaskSecret, "hunter2hunter2"},
		{"api_key colon", "api_key: s3cr3tvalue", MaskSecret, "s3cr3tvalue"},
		{"email", "owner alice@example.com failed", MaskEmail, "alice@example.com"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			m := NewMasker(MaskAll...)

			// Act
			got, counts := m.Mask(tc.in)

			// Assert
			if strings.Contains(got, tc.secret) {
				t.Fatalf("secret leaked: %q", got)
			}
			if counts[tc.category] == 0 {
				t.Fatalf("category %q not counted: %v", tc.category, counts)
			}
			if !strings.Contains(got, "[REDACTED:"+string(tc.category)+"]") {
				t.Fatalf("no placeholder in %q", got)
			}
		})
	}
}

func TestMasker_keepsKeyNameAndSurroundingText(t *testing.T) {
	// Arrange
	m := NewMasker(MaskAll...)

	// Act
	got, _ := m.Mask("error: DB_PASSWORD=hunter2hunter2 rejected")

	// Assert
	if got != "error: DB_PASSWORD=[REDACTED:secret] rejected" {
		t.Fatalf("got %q", got)
	}
}

func TestMasker_leavesOrdinaryLogsUntouched(t *testing.T) {
	// Arrange
	m := NewMasker(MaskAll...)
	in := "Back-off pulling image \"registry/app:v1\": exit code 137 password policy ok"

	// Act
	got, counts := m.Mask(in)

	// Assert
	if got != in || len(counts) != 0 {
		t.Fatalf("changed ordinary text: %q %v", got, counts)
	}
}

func TestMasker_onlyAppliesEnabledCategories(t *testing.T) {
	// Arrange
	m := NewMasker(MaskEmail)

	// Act
	got, counts := m.Mask("a@b.io AKIAIOSFODNN7EXAMPLE")

	// Assert
	if !strings.Contains(got, "AKIAIOSFODNN7EXAMPLE") || counts[MaskEmail] != 1 || counts[MaskKey] != 0 {
		t.Fatalf("got %q %v", got, counts)
	}
}

func TestMasker_nilMaskerIsNoop(t *testing.T) {
	var m *Masker
	got, counts := m.Mask("alice@example.com")
	if got != "alice@example.com" || len(counts) != 0 {
		t.Fatalf("nil masker changed text: %q %v", got, counts)
	}
}

func TestRun_masksToolResultsAndUserMessagesBeforeTheModelSeesThem(t *testing.T) {
	// Arrange
	client := &scriptedClient{responses: []*llm.Response{
		toolUse(llm.Usage{}, toolCall("c1", "GetBuild")),
		final("ok", llm.Usage{}),
	}}
	runner := &recordingRunner{result: "login failed DB_PASSWORD=hunter2hunter2 for bob@example.com"}
	cfg := newConfig(client, runner)
	cfg.Mask = NewMasker(MaskAll...)

	// Act
	res, err := Run(context.Background(), cfg, userMsg("why did alice@example.com's build fail?"))

	// Assert
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	for i, req := range client.requests {
		for _, m := range req.Messages {
			for _, secret := range []string{"hunter2hunter2", "bob@example.com", "alice@example.com"} {
				if strings.Contains(m.Text, secret) {
					t.Fatalf("request %d leaked %q: %q", i, secret, m.Text)
				}
			}
		}
	}
	if res.Masked[MaskSecret] != 1 || res.Masked[MaskEmail] != 2 {
		t.Fatalf("Masked = %v", res.Masked)
	}
}

func TestRun_masksToolFailureMessages(t *testing.T) {
	// Arrange
	client := &scriptedClient{responses: []*llm.Response{
		toolUse(llm.Usage{}, toolCall("c1", "GetBuild")),
		final("ok", llm.Usage{}),
	}}
	runner := &recordingRunner{err: errString("denied for carol@example.com")}
	cfg := newConfig(client, runner)
	cfg.Mask = NewMasker(MaskEmail)

	// Act
	_, err := Run(context.Background(), cfg, userMsg("why"))

	// Assert
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := client.requests[1].Messages[2].Text; strings.Contains(got, "carol@example.com") {
		t.Fatalf("error text leaked: %q", got)
	}
}

func TestRun_withoutMaskerSendsTextAsIs(t *testing.T) {
	// Arrange
	client := &scriptedClient{responses: []*llm.Response{final("ok", llm.Usage{})}}

	// Act
	res, err := Run(context.Background(), newConfig(client, &recordingRunner{}), userMsg("a@b.io"))

	// Assert
	if err != nil || client.requests[0].Messages[0].Text != "a@b.io" || len(res.Masked) != 0 {
		t.Fatalf("err=%v msg=%q masked=%v", err, client.requests[0].Messages[0].Text, res.Masked)
	}
}
