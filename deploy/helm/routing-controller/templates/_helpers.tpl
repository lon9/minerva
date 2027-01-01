{{/* Fails with a message naming the value. */}}
{{- define "routing-controller.requireNonEmpty" -}}
{{- if not .value -}}
{{- fail (printf "%s is required" .name) -}}
{{- end -}}
{{- end -}}
