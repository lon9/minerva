## minerva builds trigger

Start a Build

```
minerva builds trigger [flags]
```

### Options

```
      --application string       Application (name or id) the image is built for (optional)
      --builder string           buildpacks or buildkit (not needed with --existing-image; arm64 clusters support only buildkit)
      --environment string       owning Environment name or ID (default: the profile's default Environment)
      --existing-image string    use this existing image instead of building
      --git-context-dir string   directory inside the --git-url repository to build (default: the repository root)
      --git-credential string    GitCredential ID for a private repository; a GitHub App credential also supplies the --git-url
      --git-dockerfile string    Dockerfile in the --git-url repository, as a path from the repository root; needs --builder buildkit (default: <context dir>/Dockerfile)
      --git-ref string           branch, tag or commit for --git-url (default: the remote's default branch)
      --git-url string           build from this git repository (https or ssh); optional with a GitHub App --git-credential, which names the repository
  -h, --help                     help for trigger
      --project string           owning Project name or ID (default: the profile's default Project)
      --repository string        destination repository name (defaults to the Application ID)
      --request-id string        Idempotency key (at most 128 characters): retrying with the same value, --application and --repository returns the Build the first call created
      --tarball string           build from this source tarball object reference
      --timeout int32            build time limit in seconds (0 = platform default)
      --upload-dir string        upload this local directory and build it (at most 64 MiB compressed; .git, node_modules and .env files are left out)
      --wait                     wait for the Build to finish; exits non-zero if it fails
      --wait-timeout duration    how long --wait polls before giving up (default 30m0s)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva builds](minerva_builds.md)	 - Trigger and inspect Builds

