## minerva ai design

Ask the AI to design a manifest from natural-language requirements

### Synopsis

Read requirements (a file, or - for standard input) and have the AI design the resources as a manifest.
It runs with your own permissions on the Project's configured LLM, counts against its daily token
limit and can take up to three minutes. Nothing is applied: standard output is only the manifest, so
it can be piped to `minerva apply -f -` after you review it. The summary, plan, UNSUPPORTED requests
and ASSUMPTIONS the AI made go to standard error. A manifest that fails the server's validation is
not printed and the command fails.

```
minerva ai design [flags]
```

### Options

```
      --environment string   Environment to design for (optional; the AI picks one if omitted) (name or ID)
  -f, --file string          requirements file, or - for standard input
  -h, --help                 help for design
      --project string       owning Project name or ID (default: the profile's default Project)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva ai](minerva_ai.md)	 - Use AI features and manage the LLM credentials behind them

