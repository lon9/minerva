{{- define "nats.require" -}}
{{- if not .value -}}
{{- fail (printf "%s is required" .name) -}}
{{- end -}}
{{- end -}}
{{- define "nats.validate" -}}
{{- range $name, $value := dict "image.repository" .Values.image.repository "image.tag" .Values.image.tag "storage.size" .Values.storage.size "storage.storageClassName" .Values.storage.storageClassName -}}
{{- include "nats.require" (dict "name" $name "value" $value) -}}
{{- end -}}
{{- end -}}
