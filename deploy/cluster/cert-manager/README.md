# cert-manager manifests

Applied once per Platform cluster, after cert-manager itself (`values.yaml`).

- `apps-clusterissuer.yaml`, `apps-wildcard-certificate.yaml`: tenant wildcard (ADR-0080).
- `custom-domains-clusterissuer.yaml`: custom domains (ADR-0105).
- `workload-mtls.yaml`: the workload entryPoint's server certificate, the two mTLS CAs and a per-cluster
  client certificate template (docs/todo/multi-cluster-helm-implementation-todo.md, Phase 4).

## Workload cluster client certificates

The CA keys stay in the Platform cluster. For each workload cluster `<id>`:

```sh
sed "s#__CLUSTER_ID__#<id>#g" workload-mtls.yaml | kubectl apply -f -   # or only the last Certificate

# copy the issued pair and the server CA to the workload cluster
kubectl -n cert-manager get secret workload-client-<id> -o jsonpath='{.data.tls\.crt}' | base64 -d > client.crt
kubectl -n cert-manager get secret workload-client-<id> -o jsonpath='{.data.tls\.key}' | base64 -d > client.key
kubectl -n traefik get secret minerva-workload-mtls -o jsonpath='{.data.ca\.crt}' | base64 -d > server-ca.crt

kubectl --context <workload> -n iam create secret generic iam-nodeagent-backend-tls \
  --from-file=tls.crt=client.crt --from-file=tls.key=client.key --from-file=ca.crt=server-ca.crt
kubectl --context <workload> -n traefik create secret generic otlp-client-tls \
  --from-file=tls.crt=client.crt --from-file=tls.key=client.key --from-file=ca.crt=server-ca.crt
```

Client certificates last one year and renew 90 days before expiry in the Platform cluster, but the
copy in the workload cluster is **not** updated automatically: repeat the commands (and restart
iam-nodeagent and the workload Traefik) before expiry. Revoking one cluster means replacing the
client CA, which invalidates every cluster's certificate.

## Rotation on the Platform side

The Platform's Traefik reads `minerva-workload-mtls` (server certificate) and
`minerva-workload-client-ca` (client CA) through its Kubernetes provider (`TLSStore`, `TLSOption`;
`deploy/helm/traefik/templates/workload-mtls.yaml`), which watches the Secrets. A renewed server
certificate, or a replaced client CA, is served or enforced within seconds with no restart (verified
on kind, 2026-11-08). Do not mount these Secrets and name the paths in a `dynamic/*.yml` file:
Traefik does not re-read a file whose content changed and keeps the old certificate until it restarts.
The workload-cluster side is different: iam-nodeagent and the workload Traefik's OTLP exporter read
their client certificate at start, so they need the restart mentioned above.
