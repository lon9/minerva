{{/* The namespace holding the NATS signing seed Secrets. */}}
{{- define "pubsub-admin.keyNamespace" -}}
{{- default .Release.Namespace .Values.config.keyNamespace -}}
{{- end -}}

{{/* Fails with a message naming the value, for values `required` cannot judge. */}}
{{- define "pubsub-admin.requireNonEmpty" -}}
{{- if not .value -}}
{{- fail (printf "%s is required" .name) -}}
{{- end -}}
{{- end -}}
