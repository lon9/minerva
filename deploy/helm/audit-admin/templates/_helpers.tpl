{{/* Fails with a message naming the value, for values `required` cannot judge. */}}
{{- define "audit-admin.requireNonEmpty" -}}
{{- if not .value -}}
{{- fail (printf "%s is required" .name) -}}
{{- end -}}
{{- end -}}

{{/* The image shared by the Deployment and the migrate Job. */}}
{{- define "audit-admin.image" -}}
{{ .Values.image.repository }}:{{ .Values.image.tag }}
{{- end -}}

{{/* The one security context both pods use. */}}
{{- define "audit-admin.containerSecurityContext" -}}
allowPrivilegeEscalation: false
readOnlyRootFilesystem: true
capabilities:
  drop: [ALL]
{{- end -}}

{{/* Effective internal S3 endpoint: the chart's own value wins; otherwise the shared
     global.storage.internalS3Endpoint (one place to repoint every consumer, e.g. at a
     separate Storage cluster). Call with (dict "value" <own value> "root" $). */}}
{{- define "audit-admin.s3Endpoint" -}}
{{- $g := .root.Values.global | default dict -}}
{{- .value | default (dig "storage" "internalS3Endpoint" "" $g) -}}
{{- end -}}
