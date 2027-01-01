## Which CLI do I download?

Each release has two CLIs, published as separate files so that one cannot be picked up for the other:

| File | For |
|------|-----|
| `minerva-<os>-<arch>` | Tenant users: manage Projects, Applications and the rest of what runs on a minerva instance. |
| `minerva-operator-<os>-<arch>` | Platform operators only: run the instance itself (service accounts, trusted system services, identity providers, ...). |

`minerva-operator` is for the people who operate an instance. It needs a network path to the target instance's `internal` entryPoint, and tenants do not use it.

`minerva-licenses.txt` and `minerva-operator-licenses.txt` hold the license of each CLI and of the
third-party code linked into it. The source of a release is the repository at its tag.

Verify a download against `checksums.txt`.

## Known limitations

- No capacity is promised: large installations have not been measured.
- If the whole cluster is lost, tenant objects and container images are lost. Only Platform state, Database backups
  and audit archives are copied outside it, and they survive the loss of a region only if the operator chose another one.
- Only one cluster of three k3s servers is supported. Several clusters, dedicated storage or NATS clusters, and
  `minerva-operator clusters create` are experimental.
- A Database without high availability can stay down until the server it ran on is back.
- Losing a server's disk can lose the audit records accepted just before it.
- Usage figures are not for billing.
- Container images are neither published nor signed: operators build them from this repository.

The documentation in the Console has the details: "things-to-know" for tenants, "getting-started-operator" for operators.

