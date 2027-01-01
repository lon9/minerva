// Package natsinbox holds the one NATS naming rule that clients (the CLI, the
// trigger dispatcher) need without linking the control plane's AGPL-3.0
// pkg/natsaccount. It is Apache-2.0 only; do not add AGPL imports to it.
package natsinbox

// root is the shared reply namespace every NATS client uses by default.
const root = "_INBOX"

// Prefix is the only reply-subject prefix a credential may receive on: the
// per-user inbox. A client must connect with nats.CustomInboxPrefix(Prefix(key));
// the default random _INBOX.<id> inbox is refused by the subscribe permission
// (SEC-014).
func Prefix(userPublicKey string) string { return root + "." + userPublicKey }
