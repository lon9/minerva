// Package paas is the Go SDK for the minerva PaaS control plane
// (docs/design/cli-sdk-design.md 8 章). It wraps the generated gRPC stubs under
// proto/paas/**/*.pb.go with authentication and connection handling; the
// minerva CLI (cli/cmd/minerva) is built entirely on top of this package.
//
// This package (and everything under sdk/go/...) must depend only on
// proto/paas/**/*.pb.go, never on services/... or pkg/..., so it can later
// be split into its own Go module without an import rewrite (design doc 2
// 章). sdk/go/importconstraint_test.go enforces this mechanically.
package paas
