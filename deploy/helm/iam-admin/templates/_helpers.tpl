{{/* Fails with a message naming the value, for values `required` cannot judge. */}}
{{- define "iam-admin.requireNonEmpty" -}}
{{- if not .value -}}
{{- fail (printf "%s is required" .name) -}}
{{- end -}}
{{- end -}}

{{/* The image the Deployment runs. */}}
{{- define "iam-admin.image" -}}
{{ .Values.image.repository }}:{{ .Values.image.tag }}
{{- end -}}

{{/* The one security context the pod uses. */}}
{{- define "iam-admin.containerSecurityContext" -}}
allowPrivilegeEscalation: false
readOnlyRootFilesystem: true
capabilities:
  drop: [ALL]
{{- end -}}
