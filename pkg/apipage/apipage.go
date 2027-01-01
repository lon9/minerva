// Package apipage implements AIP-158's page_size fallback/clamp policy,
// shared by every List RPC across the control plane: an unspecified or
// non-positive page_size (proto3 int32 default 0) falls back to a
// service-chosen default, and an oversized one is capped at a
// service-chosen maximum rather than rejected or served unbounded.
package apipage

// Clamp applies the fallback/clamp policy to pageSize, using def and max as
// the caller's own default and cap (they commonly differ per RPC or
// service).
func Clamp(pageSize, def, max int) int {
	switch {
	case pageSize <= 0:
		return def
	case pageSize > max:
		return max
	default:
		return pageSize
	}
}
