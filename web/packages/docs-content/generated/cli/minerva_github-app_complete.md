## minerva github-app complete

Link the installation GitHub redirected back with to a Project

### Synopsis

Link the installation to the Project, from the URL GitHub redirected your browser to after
the installation (it carries installation_id, code and state). You must be the user who ran
`install-url`, and GitHub must show you as having access to the installation.

```
minerva github-app complete [flags]
```

### Options

```
      --callback-url string   the URL GitHub redirected your browser to (quote it)
  -h, --help                  help for complete
      --project string        owning Project name or ID (default: the profile's default Project)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva github-app](minerva_github-app.md)	 - Link a GitHub App installation to a Project to deploy private repositories

