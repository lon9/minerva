## minerva git-credentials create

Register a Git credential for cloning a private repository

### Synopsis

Register a Git credential in an Environment. Pass the returned ID as --git-credential
(or credential_ref) when building or deploying from a private repository.
The secret is read from files or stdin and can never be read back. The credential
is only ever sent to --host.

```
minerva git-credentials create [flags]
```

### Examples

```
  printf %s "$GITHUB_TOKEN" | minerva git-credentials create --project p --environment e \
      --name github-pat --host github.com --token-file -
  minerva git-credentials create --project p --environment e --name acme-web \
      --type github-app --github-installation 7 --github-repository 99
```

### Options

```
      --environment string                                          owning Environment name or ID (default: the profile's default Environment)
      --github-installation minerva github-app installations list   github-app: id of a linked GitHub App installation (see minerva github-app installations list)
      --github-repository minerva github-app repositories list      github-app: GitHub's id of the repository (see minerva github-app repositories list)
  -h, --help                                                        help for create
      --host string                                                 the only Git host the credential may be sent to, e.g. github.com (not for github-app)
      --known-hosts-file string                                     ssh-key: file holding the Git host's known_hosts line(s)
      --name string                                                 display name
      --project string                                              owning Project name or ID (default: the profile's default Project)
      --ssh-key-file string                                         ssh-key: file holding the deploy key, or - to read it from stdin
      --token-file string                                           https-token: file holding the access token, or - to read it from stdin
      --type string                                                 https-token, ssh-key or github-app (default "https-token")
      --username string                                             https-token: username sent with the token (default "x-access-token")
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva git-credentials](minerva_git-credentials.md)	 - Register and manage Git credentials for cloning private repositories

