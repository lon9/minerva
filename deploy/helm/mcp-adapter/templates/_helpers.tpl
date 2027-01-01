{{/* Fails with a message naming the value, for values `required` cannot judge. */}}
{{- define "mcp-adapter.requireNonEmpty" -}}
{{- if not .value -}}
{{- fail (printf "%s is required" .name) -}}
{{- end -}}
{{- end -}}

{{/* The one security context the pod uses. */}}
{{- define "mcp-adapter.containerSecurityContext" -}}
allowPrivilegeEscalation: false
readOnlyRootFilesystem: true
capabilities:
  drop: [ALL]
{{- end -}}
