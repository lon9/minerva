// Package valkeykey names keys on a Valkey that services may share (ADR-0158):
// <service>:<kind>[:<id>...]. The service segment is also the service's ACL user,
// whose only key pattern is "<service>:*".
package valkeykey

import "strings"

// Namespace is one service's part of the key space.
type Namespace string

// The services that keep data in Valkey. A new one is added here and given an
// ACL user of the same name.
const (
	IAM Namespace = "iam"
	AI  Namespace = "ai"
)

// Key joins the namespace, kind (what the value is) and ids.
func (n Namespace) Key(kind string, ids ...string) string {
	return strings.Join(append([]string{string(n), kind}, ids...), ":")
}

// Pattern is the ACL key pattern that covers the namespace.
func (n Namespace) Pattern() string { return string(n) + ":*" }
