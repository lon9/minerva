{{- define "nats-tenant.require" -}}
{{- if not .value -}}
{{- fail (printf "%s is required" .name) -}}
{{- end -}}
{{- end -}}
