{{/* Fails with a message naming the value, for values `required` cannot judge. */}}
{{- define "project-admin.requireNonEmpty" -}}
{{- if not .value -}}
{{- fail (printf "%s is required" .name) -}}
{{- end -}}
{{- end -}}

{{/* The one security context the pod uses. */}}
{{- define "project-admin.containerSecurityContext" -}}
allowPrivilegeEscalation: false
readOnlyRootFilesystem: true
capabilities:
  drop: [ALL]
{{- end -}}

{{/* The image the Deployment and the migration Job run. */}}
{{- define "project-admin.image" -}}
{{ .Values.image.repository }}:{{ .Values.image.tag }}
{{- end -}}
