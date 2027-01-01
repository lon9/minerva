package gitrepo

// The commands a workspace runs. Values reach the shell as positional parameters and are never
// part of the script. What they produce is checked by Import, not trusted: the agent can change
// its own clone as it likes.

const publishScript = `set -eu
rm -f -- "$3"
cd "$1"
g() { git -c core.hooksPath=/dev/null -c user.name=agent-orchestrator -c user.email=agent@example.invalid "$@"; }
g add -A
g diff --cached --quiet || g commit --quiet -m "Uncommitted changes left by the agent"
if [ "$(g rev-parse HEAD)" = "$2" ]; then exit 0; fi
g update-ref ` + ResultRef + ` HEAD
g bundle create --quiet "$3" ` + ResultRef + ` "^$2"
`

const checkoutScript = `set -eu
cd "$1"
git fetch --quiet --no-tags -- "$2" ` + checkedRef + `
git checkout --quiet --detach "$3"
`

// CloneCommand makes the working tree at dir from the shared repository.
func CloneCommand(sharedRepo, dir string) []string {
	return []string{"git", "clone", "--quiet", "--shared", "--", sharedRepo, dir}
}

// StartCommand puts the clone at dir on the base. The branch it was cloned from may have moved on
// since the work began.
func StartCommand(dir, base string) []string {
	return []string{"git", "-C", dir, "checkout", "--quiet", "-B", "agent-work", base}
}

// PublishCommand commits what is left in dir and writes the commits after base to bundle. It
// leaves no file if there are none, also when an earlier call wrote one.
func PublishCommand(dir, base, bundle string) []string {
	return []string{"sh", "-c", publishScript, "sh", dir, base, bundle}
}

// CheckoutCommand puts the commit of a bundle that HandOver wrote into the clone at dir.
func CheckoutCommand(dir, bundle, commit string) []string {
	return []string{"sh", "-c", checkoutScript, "sh", dir, bundle, commit}
}
