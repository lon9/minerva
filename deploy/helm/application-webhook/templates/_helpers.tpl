{{/* Fails with a message naming the value, for values `required` cannot judge (empty list/map). */}}
{{- define "application-webhook.requireNonEmpty" -}}
{{- if not .value -}}
{{- fail (printf "%s is required" .name) -}}
{{- end -}}
{{- end -}}
