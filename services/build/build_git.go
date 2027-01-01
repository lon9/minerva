package build

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	corev1 "k8s.io/api/core/v1"
)

// gitRef is a branch, tag or commit SHA: it starts with an alphanumeric (never
// '-', which git would read as an option) and has no whitespace or control
// characters. ".." is refused separately.
var gitRef = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/+@-]{0,254}$`)

// sshUser keeps the user of an ssh URL a plain name: anything starting with '-'
// could be read by ssh as an option.
var sshUser = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,31}$`)

// checkGitSource refuses a source the clone step must not run: a URL that is
// not plain https or ssh (so no file://, http:// or git://), one that embeds
// credentials (they would show in process lists and logs), and a ref git could
// read as an option. It is shared by CreateBuild, which reports the problem to
// the caller, and NewPod, which refuses to build a Build written some other way.
func checkGitSource(git *paasv1beta1.GitSource) (*url.URL, error) {
	u, err := url.Parse(git.URL)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "ssh") {
		return nil, errors.New("only https and ssh git URLs can be cloned")
	}
	if u.User != nil {
		_, hasPassword := u.User.Password()
		if u.Scheme == "https" || hasPassword {
			return nil, errors.New("the git URL must not embed credentials; use a GitCredential")
		}
		if !sshUser.MatchString(u.User.Username()) {
			return nil, errors.New("the ssh user is not a plain user name")
		}
	}
	// A credential is bound to a host, not a port: another port on the same host
	// is another service.
	if u.Scheme == "https" && u.Port() != "" && u.Port() != "443" {
		return nil, errors.New("https git URLs must use the default port")
	}
	if git.Ref != "" && (!gitRef.MatchString(git.Ref) || strings.Contains(git.Ref, "..")) {
		return nil, fmt.Errorf("git ref %q is not a plain branch, tag or commit", git.Ref)
	}
	if err := checkRepoPath("context_dir", git.ContextDir); err != nil {
		return nil, err
	}
	if err := checkRepoPath("dockerfile_path", git.DockerfilePath); err != nil {
		return nil, err
	}
	return u, nil
}

// pathSegment is one segment of a path inside the repository (context_dir,
// dockerfile_path): a plain name that cannot be read as an option and has no
// whitespace, comma or shell syntax.
var pathSegment = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._+@=-]*$`)

const maxRepoPathLength = 255

// checkRepoPath accepts an empty value (unset) or a clean relative path: no
// leading or trailing "/", no empty, "." or ".." segment. The clone step
// additionally resolves symlinks, which a name check cannot see.
func checkRepoPath(field, p string) error {
	if p == "" {
		return nil
	}
	if len(p) > maxRepoPathLength {
		return fmt.Errorf("git %s is longer than %d characters", field, maxRepoPathLength)
	}
	for seg := range strings.SplitSeq(p, "/") {
		if seg == "." || seg == ".." || !pathSegment.MatchString(seg) {
			return fmt.Errorf("git %s %q must be a plain relative path inside the repository", field, p)
		}
	}
	return nil
}

// checkDockerfileBuilder refuses a Dockerfile path for a builder that never
// reads a Dockerfile, so the setting cannot silently do nothing.
func checkDockerfileBuilder(src paasv1beta1.BuildSource, b paasv1beta1.Builder) error {
	if src.Type == paasv1beta1.BuildSourceGit && src.Git != nil && src.Git.DockerfilePath != "" && b != paasv1beta1.BuilderBuildKit {
		return errors.New("git dockerfile_path needs the buildkit builder")
	}
	return nil
}

// buildLocation is where the build step finds its inputs inside the clone.
type buildLocation struct {
	// ContextDir is the application: the build context, or the Buildpacks app.
	ContextDir string
	// DockerfileDir and DockerfileName locate the Dockerfile BuildKit reads;
	// the name is empty for BuildKit's default, Dockerfile.
	DockerfileDir, DockerfileName string
}

// sourceLocation resolves the context directory and Dockerfile of a source: the
// paths inside the clone for git, the source root otherwise.
func sourceLocation(src paasv1beta1.BuildSource) buildLocation {
	loc := buildLocation{ContextDir: sourceDir, DockerfileDir: sourceDir}
	if src.Type != paasv1beta1.BuildSourceGit || src.Git == nil {
		return loc
	}
	if src.Git.ContextDir != "" {
		loc.ContextDir = sourceDir + "/" + src.Git.ContextDir
		loc.DockerfileDir = loc.ContextDir
	}
	if p := src.Git.DockerfilePath; p != "" {
		loc.DockerfileDir, loc.DockerfileName = sourceDir, p
		if i := strings.LastIndex(p, "/"); i >= 0 {
			loc.DockerfileDir, loc.DockerfileName = sourceDir+"/"+p[:i], p[i+1:]
		}
	}
	return loc
}

// validateGitSource is checkGitSource plus the credential type that must go
// with the URL. An ssh URL needs an ssh credential because that is what carries
// the pinned host key; without one a first connection could not be verified.
func validateGitSource(git *paasv1beta1.GitSource, credentialType paasv1beta1.GitCredentialType) error {
	u, err := checkGitSource(git)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnsupportedSource, err)
	}
	switch {
	case u.Scheme == "ssh" && credentialType != paasv1beta1.GitCredentialSSHKey:
		return fmt.Errorf("%w: an ssh git URL needs an ssh-key GitCredential that pins the host key", ErrUnsupportedSource)
	case u.Scheme == "https" && credentialType == paasv1beta1.GitCredentialSSHKey:
		return fmt.Errorf("%w: an ssh-key GitCredential cannot be used with an https git URL", ErrUnsupportedSource)
	}
	return nil
}

// cloneScript fetches the source and reports the commit it resolved to. The
// URL, ref, target and output path arrive as positional arguments, never spliced
// into the script, so none of them can inject shell syntax.
//
// A credential reaches git through GIT_ASKPASS (https) or a private copy of the
// key with strict host key checking (ssh), not through the URL or argv, so it
// is not in process lists or logs. The key copy lives under TMPDIR, the
// container's own filesystem: /workspace is shared with the build step, which
// runs tenant code, and must never hold a secret.
const cloneScript = `set -eu
url=$1; ref=$2; dir=$3; out=$4; ctx=${5:-}; dockerfile_path=${6:-}
# A redirect could carry the request, and the credential with it, to another
# host; no credential helper may cache or supply one either.
export GIT_CONFIG_NOSYSTEM=1
g() { git -c http.followRedirects=false -c credential.helper= "$@"; }
cred=${GIT_CREDENTIALS_DIR:-` + mountGitCredentials + `}
tmp=${TMPDIR:-/tmp}
case "${GIT_CREDENTIAL_TYPE:-}" in
HTTPSToken)
  cat > "$tmp/git-askpass.sh" <<ASKPASS
#!/bin/sh
# Answer only a prompt for https://[user@]<credential host>, never another host.
host=\$(printf '%s' "\$1" | sed -nE "s|^[^']*'https://([^/@']*@)?([^/']*)[/'].*|\2|p" | tr 'A-Z' 'a-z')
[ -n "\$host" ] && [ "\$host" = "\${GIT_CREDENTIAL_HOST:-}" ] || exit 1
case "\$1" in
Username*) tr -d '\r\n' < "$cred/username" ;;
*) tr -d '\r\n' < "$cred/token" ;;
esac
ASKPASS
  chmod 700 "$tmp/git-askpass.sh"
  export GIT_ASKPASS="$tmp/git-askpass.sh"
  ;;
SSHKey)
  cp "$cred/ssh-privatekey" "$tmp/git-ssh-key"
  chmod 600 "$tmp/git-ssh-key"
  export GIT_SSH_COMMAND="ssh -F /dev/null -i $tmp/git-ssh-key -o IdentitiesOnly=yes -o BatchMode=yes -o StrictHostKeyChecking=yes -o UserKnownHostsFile=$cred/known_hosts"
  ;;
esac
if printf '%s' "$ref" | grep -Eq '^([0-9a-f]{40}|[0-9a-f]{64})$'; then
  g init -q "$dir"
  g -C "$dir" remote add origin "$url"
  g -C "$dir" fetch -q --depth=1 origin "$ref"
  g -C "$dir" checkout -q FETCH_HEAD
elif [ -n "$ref" ]; then
  g clone -q --depth=1 --branch="$ref" -- "$url" "$dir"
else
  g clone -q --depth=1 -- "$url" "$dir"
fi
if [ -n "$ctx" ]; then
  # A symlink in the repository must not lead the build outside the clone.
  real=$(cd "$dir/$ctx" 2>/dev/null && pwd -P) || { echo "context_dir $ctx is not a directory in the repository" >&2; exit 1; }
  root=$(cd "$dir" && pwd -P)
  case "$real" in
  "$root"/*) ;;
  *) echo "context_dir $ctx leaves the repository" >&2; exit 1 ;;
  esac
fi
if [ -n "$dockerfile_path" ]; then
  # The Dockerfile must be a regular file inside the clone; a symlink could make
  # the build read a file elsewhere on the volume.
  { [ -f "$dir/$dockerfile_path" ] && [ ! -L "$dir/$dockerfile_path" ]; } || { echo "dockerfile_path $dockerfile_path is not a regular file in the repository" >&2; exit 1; }
  real=$(cd "$dir/$(dirname "$dockerfile_path")" && pwd -P)
  root=$(cd "$dir" && pwd -P)
  case "$real" in
  "$root"|"$root"/*) ;;
  *) echo "dockerfile_path $dockerfile_path leaves the repository" >&2; exit 1 ;;
  esac
fi
sha=$(g -C "$dir" rev-parse HEAD)
printf '%s' "$sha" > "$out"
`

func cloneContainer(git *paasv1beta1.GitSource, builder paasv1beta1.Builder, prof BuildpacksProfileConfig, cfg ReconcilerConfig, o podOptions) corev1.Container {
	uid, gid := stepIdentity(builder, prof)
	env := []corev1.EnvVar{
		{Name: "HOME", Value: mountWorkspace},
		{Name: "GIT_TERMINAL_PROMPT", Value: "0"},
	}
	mounts := []corev1.VolumeMount{{Name: volumeWorkspace, MountPath: mountWorkspace}}
	if o.gitCredentialSecret != "" {
		env = append(env, corev1.EnvVar{Name: "GIT_CREDENTIAL_TYPE", Value: string(o.gitCredentialType)})
		if u, err := url.Parse(git.URL); err == nil {
			env = append(env, corev1.EnvVar{Name: "GIT_CREDENTIAL_HOST", Value: strings.ToLower(u.Hostname())})
		}
		mounts = append(mounts, corev1.VolumeMount{Name: volumeGitCredentials, MountPath: mountGitCredentials, ReadOnly: true})
		if o.gitCredentialType == paasv1beta1.GitCredentialSSHKey {
			mounts = append(mounts, corev1.VolumeMount{Name: volumeClonePasswd, MountPath: mountClonePasswd, SubPath: clonePasswdFile, ReadOnly: true})
		}
	}
	return corev1.Container{
		Name:    containerClone,
		Image:   cfg.GitImage,
		Command: []string{"/bin/sh", "-c", cloneScript, containerClone},
		// The commit the clone resolved to is its termination message, which the
		// reconciler records as Build.status.resolvedCommit.
		Args:                   []string{git.URL, git.Ref, sourceDir, terminationLogPath, git.ContextDir, git.DockerfilePath},
		TerminationMessagePath: terminationLogPath,
		Env:                    env,
		SecurityContext:        hardened(uid, gid),
		Resources:              stepResources(),
		VolumeMounts:           mounts,
	}
}
