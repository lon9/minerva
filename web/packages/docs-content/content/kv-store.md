# Using a KV store (Valkey)

A **KV store** is a managed Valkey (Redis-compatible) server that your applications and functions
in the same Environment connect to. Each KV store is its own server, reachable only from inside its
Environment, over TLS.

## Everything in it is lost on a restart

A KV store keeps its data **in memory only**. Nothing is written to disk and there are no backups,
so the contents are lost whenever the server restarts. That happens when you:

- stop the KV store (starting it again gives you an empty one),
- change its plan or eviction policy,
- rotate its password,
- or when the platform moves or upgrades the server.

Use it for caches, rate-limit counters and other data you can rebuild. Do not make it the only copy
of anything. Write your code so a missing key is normal: read through to the source of truth, and
set an expiry on cached values.

## Create one

```sh
minerva kv create --name sessions --plan small --wait
```

The plans size the data the server holds: `nano` 64 MB, `small` 256 MB, `medium` 1 GB. When memory
is full, the eviction policy decides what happens:

- `allkeys-lru` (default) evicts any key, least recently used first. Best for a cache.
- `volatile-lru` evicts only keys that have an expiry.
- `noeviction` refuses writes when full. Choose it only if your code handles the error.

Each Project has a limit on the number of KV stores and their total memory; creating one over the
limit is refused with the reason.

## Connect with TLS

The server accepts only TLS connections with a password. Read the connection details, which never
contain the password:

```sh
minerva kv connection sessions
```

It prints the host, port, user, the CA certificate and a `rediss://` URI. Point your client at that
URI and trust the CA certificate. A plain `redis://` connection is refused.

The password is returned only by an explicit, audited call:

```sh
minerva kv credentials read sessions
```

Every read is recorded in the audit log. Prefer handing the credentials to your workloads through a
Config revision that references the KV store (`kvRefs`) rather than copying them around: the values
are filled into the workload's environment when it starts and never stored in the Config.

```sh
minerva configs create app --kv-ref REDIS_URL=<kv-id>:uri --kv-ref REDIS_CA=<kv-id>:ca.crt
```

`KEY` is one of `uri`, `host`, `port`, `password` or `ca.crt`. A running workload keeps the password
it started with, so restart it after you rotate the credentials.

## Handle reconnects

A restart drops every connection. Your client must reconnect and carry on:

- turn on automatic reconnection with backoff in your client library,
- retry an idempotent command once after a reconnect,
- treat a cache miss after a reconnect as normal.

## Stop, start and rotate

```sh
minerva kv stop sessions
minerva kv start sessions
minerva kv credentials rotate sessions
```

All three lose the contents, so each asks you to confirm. A rotation tells you which Config
revisions reference the KV store: restart the workloads that use them (a function needs a new
version) so they pick up the new password.

## Change the plan

```sh
minerva kv update sessions --plan medium
```

This recreates the server, so the contents are lost. Renaming (`--display-name`) does not.

## Declare it in a manifest

`minerva apply` manages a KVStore like any other resource:

```yaml
apiVersion: minerva.dev/v1
kind: KVStore
metadata:
  name: sessions
  project: shop
  environment: prod
spec:
  plan: KV_PLAN_SMALL
  evictionPolicy: KV_EVICTION_POLICY_ALLKEYS_LRU
```

`name` cannot change. Changing `plan` or `evictionPolicy` recreates the server and empties it, and the
plan says so; replacing or pruning a KVStore needs its name typed again, like the other kinds that hold data.

## Delete

```sh
minerva kv delete sessions
```

Deleting removes the server and its data. If Config revisions still reference it, the command lists
them: a workload that pins one fails to start until the reference is removed.
