# Keeping secrets

A **secret** is a named value such as an API key or a password. It belongs to a Project, is stored
encrypted, and is read only by an explicit call that is recorded in the audit log.

A secret holds numbered **versions**. A version's value never changes: to change a secret you add a
new version.

## Create one and add a value

```sh
minerva secrets create payment-api-key --description "Key for the payment provider"
minerva secrets versions add payment-api-key --data-file ./key.txt
```

The value is taken only from a file or from standard input (`--data-file -`), never from a command
line argument, so it does not end up in your shell history. The file is stored byte for byte,
including a trailing newline. A value can be up to 64 KiB.

Do not put the value in the description or the name: both are shown to anyone who can list secrets.

## Read it

```sh
minerva secrets access payment-api-key
```

This returns the newest **enabled** version. Add `--version 3` to read a specific one. `get` and
`list` show metadata only, never a value.

## Rotate without downtime

1. Create the new value at the provider, keeping the old one valid.
2. Add it as a new version. Readers that ask for the latest version now get it.
3. Wait until every workload has picked it up. The SDKs cache a value for 60 seconds, and a workload
   that reads the secret only when it starts needs a restart. A workload that gets it from a Config
   needs a new revision and a deploy (see below).
4. Disable the old version and watch for errors. You can enable it again if something still needs it.
5. Revoke the old value at the provider, then destroy the old version.

```sh
minerva secrets versions add payment-api-key --data-file ./new-key.txt
minerva secrets versions list payment-api-key
minerva secrets versions disable payment-api-key 1
minerva secrets versions destroy payment-api-key 1
```

Destroying a version erases its value and cannot be undone.

## Let a workload read secrets

Permissions are granted per **Project**: a principal that can read one secret in a Project can read
all of them. Put secrets that need different readers in different Projects.

Reading a value needs the `secret.versions.access` permission. The predefined role
`secret.accessor` contains just that permission. Give it to a ServiceAccount, and bind your
application, function or job to that ServiceAccount:

```sh
minerva iam roles list
minerva iam role-bindings create --principal-type service_account --principal-id <service-account-id> --role <secret.accessor-role-id>
minerva iam workload-identity-bindings create --application <application-id> --service-account <service-account-id>
```

Acting as that ServiceAccount means reading the secrets. Rotating its key or binding a workload to it
needs `iam.serviceaccounts.admin` and every permission the ServiceAccount holds. Whoever already got
its key, including whoever created it, keeps what you grant it afterwards, so check who that is before
you give it `secret.accessor`.

In your code, read the secret by name with the SDK. In Go:

```go
resp, err := client.Secret.AccessSecretVersion(ctx, projectID, "payment-api-key", 0)
if err != nil {
	return err
}
key := resp.Data
```

The TypeScript (`accessSecretVersion`) and Python (`access_secret_version`) clients work the same
way. All three keep a value in memory for 60 seconds, so a rotation or a disabled version takes up to
that long to reach a running process. Do not write the value to logs, error messages or files.

## Use a secret in a Config

A Config can hand a secret to a workload as an environment variable, so the code needs no SDK call.
Name the secret and the version number; the latest version cannot be referenced.

```sh
minerva configs create app --secret-ref API_KEY=payment-api-key:2
```

You need `secret.versions.access` to do this, not only permission to edit Configs. The value is
**copied** when the revision is created, so it differs from reading with the SDK:

- adding, disabling or destroying a version afterwards does not change or take back the copy,
- to rotate, create a revision that references the new version and deploy it, then delete the old
  revisions once nothing uses them.

This cannot be done through MCP: ask a person to run the command or use the console.

## Declare secrets in a manifest

`minerva apply` can declare that a secret exists, with its description. The value is never part of
a manifest:

```yaml
apiVersion: minerva.dev/v1
kind: Secret
metadata:
  name: payment-api-key
spec:
  description: Key for the payment provider
```

A secret created this way is empty. If a Config in the same manifest references it, the plan warns
you, and `minerva plan` prints the command: `minerva secrets versions add payment-api-key --project <project-id> --data-file -`.
Add the value, then apply again.
Pruning a secret asks you to retype its name, and it can be restored as described below.

## Delete and restore

```sh
minerva secrets delete payment-api-key
minerva secrets list --show-deleted
minerva secrets restore payment-api-key
```

A deleted secret cannot be read. It can be restored for 7 days, after which it is removed for good.
Its name cannot be reused until then. Deleting a Project removes its secrets without that grace
period.
