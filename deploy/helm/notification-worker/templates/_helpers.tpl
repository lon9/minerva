{{/* Fails with a message naming the value, for values `required` cannot judge. */}}
{{- define "notification-worker.requireNonEmpty" -}}
{{- if not .value -}}
{{- fail (printf "%s is required" .name) -}}
{{- end -}}
{{- end -}}

{{/* The image the Deployment runs. */}}
{{- define "notification-worker.image" -}}
{{ .Values.image.repository }}:{{ .Values.image.tag }}
{{- end -}}

{{/* The one security context the pod uses. */}}
{{- define "notification-worker.containerSecurityContext" -}}
allowPrivilegeEscalation: false
readOnlyRootFilesystem: true
capabilities:
  drop: [ALL]
{{- end -}}
