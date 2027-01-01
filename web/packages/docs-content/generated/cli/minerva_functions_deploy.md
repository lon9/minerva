## minerva functions deploy

Build a source, create a version from it and activate it

### Synopsis

Build a source, create a FunctionVersion from it and activate it, as one operation. It returns at once
with the build ID unless --wait is given; follow the rollout with `functions get` and `functions versions get`.
With --wait it waits for the Build, then for the new version to be ready, and exits non-zero if either fails.

```
minerva functions deploy <name-or-id> [flags]
```

### Options

```
      --arg stringArray          container argument (repeatable)
      --command stringArray      override the image entrypoint (repeat per word)
      --config string            ConfigRevision name in the same Environment
      --entry-point string       Functions Framework function name (required for a source that is built)
      --env stringArray          literal, non-secret NAME=VALUE environment variable (repeatable)
      --environment string       owning Environment name or ID (default: the profile's default Environment)
      --existing-image string    use this existing image instead of building
      --git-context-dir string   directory inside the --git-url repository to build (default: the repository root)
      --git-credential string    GitCredential ID for a private repository; a GitHub App credential also supplies the --git-url
      --git-ref string           branch, tag or commit for --git-url (default: the remote's default branch)
      --git-url string           build from this git repository (https or ssh); optional with a GitHub App --git-credential, which names the repository
  -h, --help                     help for deploy
      --project string           owning Project name or ID (default: the profile's default Project)
      --request-id string        Idempotency key (at most 128 characters): retrying with the same value returns the build of the first deploy
      --runtime string           language runtime for a source that is built: nodejs, python or go (--source-dir: nodejs or python)
      --source-dir string        build from the files in this directory (at most 16 UTF-8 text files, 64 KiB in total; .git and node_modules are skipped)
      --upload-dir string        upload this local directory and build it, for code too large for --source-dir (at most 64 MiB compressed; .git, node_modules and .env files are left out)
      --wait                     wait for the Build and the new version to finish; exits non-zero if it fails
      --wait-timeout duration    how long --wait polls before giving up (default 30m0s)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva functions](minerva_functions.md)	 - Manage Functions and their versions

