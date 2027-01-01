{{- define "clickhouse.require" -}}
{{- if not .value -}}
{{- fail (printf "%s is required" .name) -}}
{{- end -}}
{{- end -}}

{{- define "clickhouse.validate" -}}
{{- range $name, $value := dict "image.repository" .Values.image.repository "image.tag" .Values.image.tag "keeper.image.repository" .Values.keeper.image.repository "keeper.image.tag" .Values.keeper.image.tag "storage.size" .Values.storage.size "storage.storageClassName" .Values.storage.storageClassName "keeper.storage.storageClassName" .Values.keeper.storage.storageClassName "usersSecretName" .Values.usersSecretName "distributedDDL.passwordSecretRef.name" .Values.distributedDDL.passwordSecretRef.name -}}
{{- include "clickhouse.require" (dict "name" $name "value" $value) -}}
{{- end -}}
{{- if lt (int .Values.keeper.replicas) 1 -}}
{{- fail "keeper.replicas must be at least 1" -}}
{{- end -}}
{{- if eq (mod (int .Values.keeper.replicas) 2) 0 -}}
{{- fail "keeper.replicas must be odd: an even Raft ensemble tolerates no more failures than one fewer" -}}
{{- end -}}
{{- end -}}

{{/* Comma-free list of the Keeper pods' headless DNS names. */}}
{{- define "clickhouse.keeperHost" -}}
keeper-{{ .i }}.keeper-headless.{{ .ns }}.svc
{{- end -}}

{{- define "clickhouse.claim" -}}
- metadata:
    name: data
  spec:
    accessModes: [ReadWriteOnce]
    storageClassName: {{ .storageClassName | quote }}
    resources:
      requests:
        storage: {{ .size | quote }}
{{- end -}}
