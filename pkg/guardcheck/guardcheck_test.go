package guardcheck_test

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/lon9/minerva/pkg/guardcheck"
)

type handler interface {
	Direct()
	Delegated()
	Open()
	Exempt()
	NotImplemented()
}

const fixture = `package fixture

type Server struct{}

func (s *Server) requirePermission() error { return nil }

func (s *Server) Direct() {
	if err := s.requirePermission(); err != nil {
		return
	}
}

func (s *Server) Delegated() { s.do() }

func (s *Server) do() { _ = s.requirePermission() }

func (s *Server) Open() {}

func (s *Server) Exempt() {}
`

func writeFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "server.go"), []byte(fixture), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestUnguarded_reportsOnlyImplementedMethodsWithoutAGuardCall(t *testing.T) {
	// Arrange
	dir := writeFixture(t)
	iface := reflect.TypeOf((*handler)(nil)).Elem()

	// Act
	got, err := guardcheck.Unguarded(dir, "Server", iface, []string{"requirePermission"}, []string{"Exempt"})

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"Open"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Unguarded = %v, want %v", got, want)
	}
}

func TestUnguarded_failsWhenTheReceiverHasNoMethods(t *testing.T) {
	// Arrange
	dir := writeFixture(t)
	iface := reflect.TypeOf((*handler)(nil)).Elem()

	// Act
	_, err := guardcheck.Unguarded(dir, "Missing", iface, []string{"requirePermission"}, nil)

	// Assert
	if err == nil {
		t.Fatal("want an error for a receiver that does not exist, got nil")
	}
}
