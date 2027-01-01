

{{/* Effective internal S3 endpoint: the chart's own value wins; otherwise the shared
     global.storage.internalS3Endpoint (one place to repoint every consumer, e.g. at a
     separate Storage cluster). Call with (dict "value" <own value> "root" $). */}}
{{- define "backup-replicator.s3Endpoint" -}}
{{- $g := .root.Values.global | default dict -}}
{{- .value | default (dig "storage" "internalS3Endpoint" "" $g) -}}
{{- end -}}

{{/* The rclone remotes: src (SeaweedFS), and crypt over remote (the replica). The CronJob and the
     restore Job share them, so that what one wrote the other can read.
     Call with (dict "root" $ "sourceSecret" <Secret name> "replicaSecret" <Secret name>). */}}
{{- define "backup-replicator.env" -}}
{{- $d := .root.Values.destination -}}
- name: RCLONE_CONFIG_SRC_TYPE
  value: s3
- name: RCLONE_CONFIG_SRC_PROVIDER
  value: Other
- name: RCLONE_CONFIG_SRC_ENDPOINT
  value: {{ include "backup-replicator.s3Endpoint" (dict "value" .root.Values.source.endpointURL "root" .root) | quote }}
- name: RCLONE_CONFIG_SRC_ACCESS_KEY_ID
  valueFrom: {secretKeyRef: {name: {{ .sourceSecret | quote }}, key: ACCESS_KEY_ID}}
- name: RCLONE_CONFIG_SRC_SECRET_ACCESS_KEY
  valueFrom: {secretKeyRef: {name: {{ .sourceSecret | quote }}, key: ACCESS_SECRET_KEY}}
- name: RCLONE_CONFIG_REMOTE_TYPE
  value: s3
- name: RCLONE_CONFIG_REMOTE_PROVIDER
  value: Other
# The bucket exists; without this rclone asks to create it, which a key limited to it may not.
- name: RCLONE_CONFIG_REMOTE_NO_CHECK_BUCKET
  value: "true"
{{- with $d.region }}
- name: RCLONE_CONFIG_REMOTE_REGION
  value: {{ . | quote }}
{{- end }}
- name: RCLONE_CONFIG_REMOTE_ENDPOINT
  value: {{ $d.endpointURL | quote }}
- name: RCLONE_CONFIG_REMOTE_ACCESS_KEY_ID
  valueFrom: {secretKeyRef: {name: {{ .replicaSecret | quote }}, key: ACCESS_KEY_ID}}
- name: RCLONE_CONFIG_REMOTE_SECRET_ACCESS_KEY
  valueFrom: {secretKeyRef: {name: {{ .replicaSecret | quote }}, key: ACCESS_SECRET_KEY}}
- name: ENCRYPTION_KEY
  valueFrom: {secretKeyRef: {name: {{ .replicaSecret | quote }}, key: ENCRYPTION_KEY}}
- name: RCLONE_CONFIG_CRYPT_TYPE
  value: crypt
- name: RCLONE_CONFIG_CRYPT_REMOTE
  value: {{ printf "remote:%s" $d.bucket | quote }}
# Readable names so a restore can list by bucket and object name.
- name: RCLONE_CONFIG_CRYPT_FILENAME_ENCRYPTION
  value: "off"
{{- end -}}

{{- define "backup-replicator.securityContext" -}}
runAsNonRoot: true
runAsUser: 65532
allowPrivilegeEscalation: false
readOnlyRootFilesystem: true
capabilities:
  drop: [ALL]
{{- end -}}
