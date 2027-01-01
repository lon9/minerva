package observability

import (
	"context"
	"testing"
)

func TestNewResource_setsServiceAttributes(t *testing.T) {
	// Arrange
	cfg := Config{ServiceName: "iam-authz", ServiceVersion: "v1.2.3"}

	// Act
	res, err := newResource(context.Background(), cfg)

	// Assert
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	attrs := res.Set()

	name, ok := attrs.Value("service.name")
	if !ok || name.AsString() != "iam-authz" {
		t.Fatalf("expected service.name=iam-authz, got %v (present=%v)", name, ok)
	}

	version, ok := attrs.Value("service.version")
	if !ok || version.AsString() != "v1.2.3" {
		t.Fatalf("expected service.version=v1.2.3, got %v (present=%v)", version, ok)
	}

	namespace, ok := attrs.Value("service.namespace")
	if !ok || namespace.AsString() != "minerva" {
		t.Fatalf("expected service.namespace=minerva, got %v (present=%v)", namespace, ok)
	}

	if _, ok := attrs.Value("service.instance.id"); !ok {
		t.Fatal("expected service.instance.id to be set")
	}
}
