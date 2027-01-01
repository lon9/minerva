// Package confine runs a program that sees the system's own directories, one directory of its
// caller and no process but its own. It has the uid of its caller, whose files and environment it
// could read otherwise.
//
// It needs no privilege, only a system that lets ordinary users make namespaces. gVisor does.
package confine

// Spec is a program and what it may see.
type Spec struct {
	// Program is the path or name of the program.
	Program string
	// Dir is the one directory it can write to. A directory "root" is made in it.
	Dir string
	// Show are more paths it sees, as they are.
	Show []string
}
