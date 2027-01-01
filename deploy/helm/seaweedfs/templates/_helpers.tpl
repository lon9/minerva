{{- define "seaweedfs.require" -}}
{{- if not .value -}}
{{- fail (printf "%s is required" .name) -}}
{{- end -}}
{{- end -}}

{{- define "seaweedfs.validate" -}}
{{- range $name, $value := dict "allowedOrigin" .Values.allowedOrigin "s3SecretName" .Values.s3SecretName -}}
{{- include "seaweedfs.require" (dict "name" $name "value" $value) -}}
{{- end -}}
{{- if contains "*" .Values.allowedOrigin -}}
{{- fail "allowedOrigin must name the Web Console origin, not a wildcard (ADR-0101)" -}}
{{- end -}}
{{- if or (lt (int .Values.master.replicas) 1) (eq (mod (int .Values.master.replicas) 2) 0) -}}
{{- fail "master.replicas must be odd (1, 3, ...): an even number of masters cannot keep a Raft majority" -}}
{{- end -}}
{{- $store := .Values.filer.metadataStore -}}
{{- if not (has $store.type (list "" "postgres")) -}}
{{- fail "filer.metadataStore.type must be empty (local leveldb) or postgres" -}}
{{- end -}}
{{- if eq $store.type "postgres" -}}
{{- include "seaweedfs.require" (dict "name" "filer.metadataStore.postgres.host" "value" $store.postgres.host) -}}
{{- include "seaweedfs.require" (dict "name" "filer.metadataStore.postgres.passwordSecretName" "value" $store.postgres.passwordSecretName) -}}
{{- if regexMatch "^[0-9.]+$|:" $store.postgres.host -}}
{{- fail "filer.metadataStore.postgres.host must be a DNS name: the proxy beside the filer looks it up" -}}
{{- end -}}
{{- if lt (int $store.postgres.maxConnections) 1 -}}
{{- fail "filer.metadataStore.postgres.maxConnections must be at least 1" -}}
{{- end -}}
{{- end -}}
{{- if lt (int .Values.filer.replicas) 1 -}}
{{- fail "filer.replicas must be at least 1" -}}
{{- end -}}
{{- if gt (int .Values.filer.replicas) 1 -}}
{{- if ne $store.type "postgres" -}}
{{- fail "filer.replicas above 1 must use filer.metadataStore.type=postgres: a local leveldb is private to one filer" -}}
{{- end -}}
{{- if not .Values.s3Gateway.enabled -}}
{{- fail "filer.replicas above 1 must set s3Gateway.enabled=true: the in-process S3 gateway cannot front several filers" -}}
{{- end -}}
{{- end -}}
{{- $code := toString .Values.defaultReplication -}}
{{- if not (regexMatch "^[0-9]{3}$" $code) -}}
{{- fail "defaultReplication must be a three-digit code such as 000 or 001" -}}
{{- end -}}
{{- $copies := add 1 (add (int (substr 0 1 $code)) (add (int (substr 1 2 $code)) (int (substr 2 3 $code)))) -}}
{{- if lt (int .Values.volume.replicas) (int $copies) -}}
{{- fail (printf "volume.replicas must be at least %d for defaultReplication %s (it keeps %d copies of each volume)" (int $copies) $code (int $copies)) -}}
{{- end -}}
{{- end -}}

{{/* All filer addresses, comma separated: what `weed s3 -filer` takes for HA. */}}
{{- define "seaweedfs.filers" -}}
{{- $ns := .Release.Namespace -}}
{{- $addrs := list -}}
{{- range $i := until (int .Values.filer.replicas) -}}
{{- $addrs = append $addrs (printf "seaweedfs-filer-%d.seaweedfs-filer.%s.svc:8888" $i $ns) -}}
{{- end -}}
{{- join "," $addrs -}}
{{- end -}}

{{/* All master addresses, comma separated: what -peers, -mserver and -master take. */}}
{{- define "seaweedfs.masters" -}}
{{- $ns := .Release.Namespace -}}
{{- $hosts := list -}}
{{- range $i := until (int .Values.master.replicas) -}}
{{- $hosts = append $hosts (printf "seaweedfs-master-%d.seaweedfs-master.%s.svc:9333" $i $ns) -}}
{{- end -}}
{{- join "," $hosts -}}
{{- end -}}

{{/* HAProxy's resolver ignores the search list, so a Service needs its full name. */}}
{{- define "seaweedfs.metadataHost" -}}
{{- if hasSuffix ".svc" . -}}{{ . }}.cluster.local{{- else -}}{{ . }}{{- end -}}
{{- end -}}

{{- define "seaweedfs.image" -}}
{{ .Values.image.repository }}:{{ .Values.image.tag }}
{{- end -}}

{{/* The image entrypoint chowns /data and su-execs to uid 1000 when started as
root, which fails with all capabilities dropped (CrashLoop, verified on kind
2026-10-01). Start as uid 1000 with fsGroup so it skips that path. */}}
{{- define "seaweedfs.podSecurityContext" -}}
runAsNonRoot: true
runAsUser: 1000
runAsGroup: 1000
fsGroup: 1000
seccompProfile:
  type: RuntimeDefault
{{- end -}}

{{- define "seaweedfs.containerSecurityContext" -}}
allowPrivilegeEscalation: false
capabilities:
  drop: [ALL]
{{- end -}}

{{- define "seaweedfs.claim" -}}
- metadata:
    name: data
  spec:
    accessModes: [ReadWriteOnce]
    {{- with .storageClassName }}
    storageClassName: {{ . | quote }}
    {{- end }}
    resources:
      requests:
        storage: {{ .size | quote }}
{{- end -}}
