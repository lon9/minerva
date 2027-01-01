# Using a Volume

A **Volume** is a persistent disk of an Environment that an Application or a Job mounts at a path.
Files written there survive restarts, updates and stopping the Application.

## When to use it, and when not to

Use a Volume for files a single workload needs to keep: an upload spool, a local cache you would
rather not rebuild, a model file.

- **Do not run a database on it.** Use a [Database](things-to-know.md) instead; it is backed up and
  can fail over. A Volume has **no backup and no snapshot**.
- **Only one writer.** A Volume can be mounted by workloads that run one copy at a time. An
  Application that mounts a Volume is limited to **1 replica** and cannot use canary or Blue/Green
  releases. The request is refused when you create or change it.
- Functions cannot mount a Volume. Workspaces can mount only a **shared** Volume (see
  [Shared Volumes](#shared-volumes-rwx)).

## Create one and mount it

```sh
minerva volumes create --name uploads --size-gb 5
minerva applications update web --volume uploads:/data
```

`--volume name-or-id:/path` can be repeated, and it replaces the whole list of mounts. Jobs take the
same flag on `jobs create` and `jobs update`.

A new Volume shows `PENDING` until the first Pod uses it ("waiting for first use"). That is normal.

Mount paths must be absolute. `/`, `/proc`, `/sys`, `/dev`, `/etc`, `/var/run` and anything under
them, paths with `..`, and the same path twice are refused.

## Limits

| | Limit |
|---|---|
| One Volume | 1-10 GiB |
| All Volumes of an Environment | 50 GiB |
| Volumes in a Project | 20 |

You can **grow** a Volume (`minerva volumes update uploads --size-gb 8`) but not shrink it. Growing
needs the cluster's storage to support expansion; if it does not, the Volume reports `ResizeFailed`.
You pay for the provisioned size for as long as the Volume exists, including while the Application
is stopped.

## When the data is lost

The data is deleted when:

- you delete the Volume (`minerva volumes delete`),
- you delete the Environment or the Project that holds it.

A Volume is created with **delete protection on**. Delete is refused while the protection is on, and
while an Application or Job still mounts the Volume. An Environment that holds a protected Volume
cannot be deleted either, until you turn the protection off.

Deleting the **Project** is different: when its 30-day grace period ends, its Volumes and Databases
are removed even with delete protection on. To keep them, undelete the Project before then.

```sh
minerva volumes update uploads --deletion-protection=false
minerva volumes delete uploads
```

Replacing a Volume in a manifest deletes its data, so `apply` warns before doing it.

## Shared Volumes (RWX)

A Volume made with `--access-mode rwx` is shared: several Workspaces and one Application can use it
at the same time, for example an orchestrator Application that clones a repository and Workspaces
that build and test it. The mode cannot be changed later (changing it in a manifest replaces the
Volume and deletes its data).

It exists only where the platform has enabled RWX. If it has not, creating the Volume is refused
with `FAILED_PRECONDITION`. Ask your platform operator.

```sh
minerva volumes create --name repo --size-gb 5 --access-mode rwx
minerva workspaces create --name w1 --image <image> --task-id <task-uuid> \
  --volume repo:/repo:/objects
```

`--volume name-or-id:/mount[:/shared-mount]` can be given up to twice and needs the permission
`workspace.workspaces.mountVolume`. Each Workspace sees only its own directory of the Volume
(`tasks/<task-id>`, or `workspaces/<workspace-id>` without `--task-id`) at `/mount`. The Volume's
`shared/` directory appears read-only at the optional second path. You cannot choose the directory.
A Volume that a Task owns is deleted when the Task closes.

A change made in one Workspace shows up in the others within tens of milliseconds (on a platform whose
storage is set up for it; ask your operator).

### Sharing a repository

A shared Volume is slow for many small files: a working tree of 7,000 files takes about 200 seconds
to check out on it, against about 4 seconds on local disk, and `git status` and builds are slower in
proportion. **Do not put a working tree, build output or caches on a shared Volume.** Share a bare
repository instead, and keep the working tree on the Workspace's own disk:

```sh
# the Application, once: put the repository in the Volume's shared/ directory
git clone --bare <url> shared/repo.git && git -C shared/repo.git gc

# in each Workspace: a local working tree that borrows the objects (read-only), and a place to push to
git clone --shared /objects/repo.git /work/repo
git init --bare /repo/out.git            # once; /repo is the Workspace's own directory
git -C /work/repo push /repo/out.git HEAD:refs/heads/result
```

The Application fetches the result from `tasks/<task-id>/out.git`, checks it, and pushes it with its
own Git credentials, which never reach the Workspace. Do not run `git gc` or `git prune` on the shared
repository while Workspaces borrow from it (`--shared` clones break), and do not use `git worktree`.

## File locks

On a normal (single-writer) Volume, file locks (`flock`, `fcntl`) work as on any disk. On a shared
Volume they **do not work across Workspaces**: a lock taken in one gVisor sandbox is not seen by
another. Do not rely on `flock` between Workspaces (SQLite and some package managers do): use an
atomic rename or one writer per file, keep such work on local disk, and never run a database on a
shared Volume.

## Jobs

A Job can mount a Volume with one run at a time. Creating a Job is refused if another Job that uses
the same Volume could run at the same moment, or if an Application is using it. Scheduled runs that
would overlap are skipped.
