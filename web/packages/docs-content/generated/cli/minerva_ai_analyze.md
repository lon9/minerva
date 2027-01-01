## minerva ai analyze

Ask the AI to find the cause of a failed Build, Release or Application

### Synopsis

Investigate a failed deployment with read-only tools and print a diagnosis. It runs with your own
permissions on the Project's configured LLM, which counts against its daily token limit and can take
up to two minutes. EVIDENCE is quoted from what the tools actually returned; PROBABLE CAUSE is a
hypothesis built on it.

```
minerva ai analyze [flags]
```

### Options

```
      --application string   Application ID to investigate
      --build string         Build ID to investigate
      --environment string   owning Environment name or ID (default: the profile's default Environment)
  -h, --help                 help for analyze
      --project string       owning Project name or ID (default: the profile's default Project)
      --release string       Release ID to investigate
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva ai](minerva_ai.md)	 - Use AI features and manage the LLM credentials behind them

