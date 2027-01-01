## minerva ai chat

Ask the AI about a Project's resources (read-only)

### Synopsis

Ask a question and get an answer built from read-only tools run with your own permissions. With a
question as arguments it answers once; without one it reads questions from standard input, one per
line, and keeps the conversation for follow-ups. Nothing is stored on the server: the history lives
only in this process. Each answer counts against the Project's daily token limit. Tool names are
printed to standard error as they run.

```
minerva ai chat [question...] [flags]
```

### Options

```
  -h, --help             help for chat
      --project string   owning Project name or ID (default: the profile's default Project)
```

### Options inherited from parent commands

```
  -o, --output string    Output format: table, json, or yaml (default table)
      --profile string   profile to use for this invocation (default: config.yaml's default_profile)
      --verbose          show the raw gRPC status alongside friendly error messages
```

### SEE ALSO

* [minerva ai](minerva_ai.md)	 - Use AI features and manage the LLM credentials behind them

