## minerva github-app install-url

Print the GitHub URL where you install the App for a Project

### Synopsis

Print the GitHub URL where you install the platform's GitHub App. The URL carries a state
valid for 10 minutes and bound to you. After installing, GitHub redirects your browser to the
platform; run `minerva github-app complete --callback-url <that URL>` if the redirect did not
finish the link for you.

```
minerva github-app install-url [flags]
```

### Options

```
  -h, --help             help for install-url
      --project string   owning Project name or ID (default: the profile's default Project)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva github-app](minerva_github-app.md)	 - Link a GitHub App installation to a Project to deploy private repositories

