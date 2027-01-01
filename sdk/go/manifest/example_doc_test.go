package manifest_test

import (
	"os"
	"testing"

	"github.com/lon9/minerva/sdk/go/manifest"
)

// The manifest shown in the README must stay valid.
func TestParse_ReadmeExample(t *testing.T) {
	// Arrange
	f, err := os.Open("../../../docs/examples/shop.yaml")
	if err != nil {
		t.Fatalf("open example: %v", err)
	}
	defer f.Close()

	// Act
	got, err := manifest.Parse(f)

	// Assert
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(got) != 5 {
		t.Fatalf("len = %d, want 5", len(got))
	}
}
