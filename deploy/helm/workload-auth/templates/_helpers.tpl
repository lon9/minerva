{{/* Fails with a message naming the value, for values `required` cannot judge. */}}
{{- define "workload-auth.requireNonEmpty" -}}
{{- if not .value -}}
{{- fail (printf "%s is required" .name) -}}
{{- end -}}
{{- end -}}
