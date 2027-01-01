# Things to know before you rely on it

Behaviors that are by design but not obvious from the commands. Read this before you hand an AI
client access, remove a member, disable a service, or delete something.

## Access

- **An MCP client acts with your whole account.** The MCP endpoint accepts the same token as the
  gateway, and there is no narrower scope for MCP. A client you authorize can do anything you can do.
  Destructive tools are only offered to clients that support confirmation prompts (MCP elicitation),
  so that confirmation is the only guard: use a client you trust, and revoke it when you stop using it.
- **`X-Minerva-Principal-Id` is only trustworthy on the authenticated public route.** The gateway sets
  it after it has verified the caller. On a Function's public route and its internal route, minerva
  clears it before the request reaches your code, so a caller cannot forge it. Do not read it from
  any other path.
- **Removing someone from an Organization does not remove their Project permissions.** Role bindings
  on a Project stay until you delete them. After removing a member, also review the Project's role
  bindings.
- **`DisableService` keeps the resources.** Disabling a service for a Project only turns the service
  off for new requests. Its existing resources (Buckets, Topics, Databases, ...) and the role bindings
  the service granted stay in place and keep counting against your limits. Delete them first if you
  want them gone.

## What deleting does

Not every delete can be undone. Check this table before you run one.

| Resource | What happens | Undo |
|---|---|---|
| Project | Marked for deletion; its workloads are suspended. After 30 days it is purged. | `minerva projects undelete` within the 30 days |
| Bucket | Soft-deleted; kept for 7 days by default | Restore it within that time |
| Database | Delete protection must be off to delete it; the backups are kept for 7 days afterwards | Restore from the backup |
| Environment | Removed at once. Refused while a Database with delete protection is in it | None |
| Application, Function, Topic, Subscription, Config, Custom domain | Removed at once | None |

`minerva projects delete` reports that the deletion was requested; the Project stays listed during
the 30 days with the status `DELETE_REQUESTED`.

## When a server fails

One server of the platform may stop. What you run comes back by itself, but not everything keeps answering
in the meantime:

- An **Application** with two or more replicas goes on; some requests fail or wait for about a minute. With
  one replica it is down until it has started on another server, which takes six minutes or more.
- A **Database** created with `--high-availability` switches to another copy. Writes failed for one to two
  minutes when we tried it, and no write it had confirmed was lost.
- A **Database** without it can be **down until that server is back**. If the server does not come back,
  restore the Database from its backup.
- A **Bucket** may not answer for about two minutes. An upload that was confirmed is kept; send again one
  that was not.
- A **Function** answers again within about six minutes; until then some calls may be slow or fail.

Retry failed requests, and use high availability for a Database you cannot do without.

## What a backup covers

Minerva backs up **Databases**, and copies those backups to storage outside the cluster once a day. The
platform also backs up its own records, which hold your settings. Your other data has no such copy:

| Your data | If one disk or node fails | If the whole cluster is lost |
|---|---|---|
| Database | Kept, or restored from its backup | Restored from the last daily copy; later changes are lost |
| Audit archive, if you turned it on | Kept | Restored from the last daily copy |
| Secrets, Configs, Project settings and members | Kept | Restored with the platform; the last hour of changes may be lost |
| Objects in a Bucket | Kept: there are two copies | **Lost** |
| Container images | Kept: there are two copies | **Lost**; build them again from the source |
| Volumes, KV stores, Pub/Sub messages | May be lost; none has a backup | **Lost** |

Keep your own copy, somewhere else, of every object you cannot make again. The copies may also be in the
same region as the cluster: ask the operator of your instance whether they would survive losing it.

## Limits

Each Project has a count limit for custom domains, Buckets, Topics and Subscriptions. The limit is
checked when you create a resource, and the error names the current count. To see where you stand
before you hit it:

```sh
minerva projects quota
```

It prints the used, limit and remaining count for each resource. A service that is not enabled or
does not answer is reported on standard error, and the rest is still shown. How many Applications,
Functions and Databases the cluster can hold is a capacity limit that you cannot change, so it is
not listed. To raise a limit, ask the operator of your instance.

**There is no promised capacity.** Large installations (tens of thousands of Applications) have not been
measured, so a limit on your Project is not a guarantee that the cluster has room for that much.

**Do not bill anyone from `minerva usage`.** An hour that could not be measured within
about three hours stays missing, and a closed hour is never corrected. Use the figures to follow trends.
