{{/* Fails with a message naming the value, for values `required` cannot judge. */}}
{{- define "metering-admin.requireNonEmpty" -}}
{{- if not .value -}}
{{- fail (printf "%s is required" .name) -}}
{{- end -}}
{{- end -}}

{{/* The image shared by the Deployment and the migration Job. */}}
{{- define "metering-admin.image" -}}
{{ .Values.image.repository }}:{{ .Values.image.tag }}
{{- end -}}

{{/* The one security context both pods use. */}}
{{- define "metering-admin.containerSecurityContext" -}}
allowPrivilegeEscalation: false
readOnlyRootFilesystem: true
capabilities:
  drop: [ALL]
{{- end -}}
