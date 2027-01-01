{{/* Fails with a message naming the value, for values `required` cannot judge. */}}
{{- define "storage-admin.requireNonEmpty" -}}
{{- if not .value -}}
{{- fail (printf "%s is required" .name) -}}
{{- end -}}
{{- end -}}

{{/* The image shared by the Deployment and any future Job. */}}
{{- define "storage-admin.image" -}}
{{ .Values.image.repository }}:{{ .Values.image.tag }}
{{- end -}}

{{/* The one security context the pod uses. */}}
{{- define "storage-admin.containerSecurityContext" -}}
allowPrivilegeEscalation: false
readOnlyRootFilesystem: true
capabilities:
  drop: [ALL]
{{- end -}}
