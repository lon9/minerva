# Traefik CRDs

Helm installs a chart's `crds/` on the **first install only** and never upgrades them. The
`deploy/helm/traefik` wrapper vendors the upstream Traefik chart, so after a chart bump a cluster
keeps the CRDs of the version it was first installed with. Nothing fails loudly: the API server
prunes a field the CRD does not know, so a Middleware or IngressRoute can lose a setting that the
new Traefik, or the Orchestrator that generates tenant routes, relies on.

`apply.sh` brings the cluster's `traefik.io` CRDs to the ones of the vendored chart.

## When

Every time `deploy/helm/traefik/Chart.yaml` moves to a new upstream chart version, **before**
`helm upgrade` of the `traefik` release. The chart's release notes say "This release includes a CRD
update" for most bumps; the script is safe to run when they do not (it is idempotent).

`make dev-stack-up` (`stack.sh up`) runs it for the dev cluster as part of the traefik release.

## How

```sh
# kubectl pointed at the cluster (the Platform and every workload cluster that runs this Traefik)
DRY_RUN=1 deploy/cluster/traefik-crds/apply.sh   # server-side dry run: validates, changes nothing
deploy/cluster/traefik-crds/apply.sh             # apply, then wait for Established
```

The script reads the chart version from `deploy/helm/traefik/Chart.yaml`, takes the CRDs from the
vendored `charts/traefik-<version>.tgz` (running `helm dependency build` when it is missing), and
applies only the `traefik.io` CRDs. Traefik Hub's `hub.traefik.io` CRDs stay out: nothing here runs
Hub. To use another archive: `apply.sh path/to/traefik-X.Y.Z.tgz`.

They are applied server-side (the CRDs outgrow the last-applied annotation of a client-side apply)
with the field manager `minerva-traefik-crds`, so a later run takes over whatever an earlier one
set. Existing IngressRoutes, Middlewares and the like are not touched; a CRD update only adds
schema.

## Check

```sh
kubectl get crd middlewares.traefik.io -o jsonpath='{.metadata.managedFields[*].manager}{"\n"}'
```

`minerva-traefik-crds` in that list means the cluster's CRDs came from this script at least once.
It does not say they are current: after a chart bump run the script again (it is idempotent).

## Why a script and not `crds/` in our chart

The CRDs belong to the upstream chart and come with its version. Copying them into this repository
would duplicate about 20 files per bump and drift from the chart; reading them from the vendored
archive keeps the chart version in `Chart.yaml` the single source.
