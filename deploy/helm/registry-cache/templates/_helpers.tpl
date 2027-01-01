{{- define "registry-cache.requireNonEmpty" -}}
{{- if not .value -}}
{{- fail (printf "%s is required" .name) -}}
{{- end -}}
{{- end -}}

{{- define "registry-cache.validate" -}}
{{- range $name, $value := dict "image.repository" .Values.image.repository "image.tag" .Values.image.tag "upstream.host" .Values.upstream.host "token.realm" .Values.token.realm "token.service" .Values.token.service -}}
{{- include "registry-cache.requireNonEmpty" (dict "name" $name "value" $value) -}}
{{- end -}}
{{- if not (has .Values.upstream.scheme (list "http" "https")) -}}
{{- fail "upstream.scheme must be http or https" -}}
{{- end -}}
{{- if regexMatch "^[a-z]+://" .Values.upstream.host -}}
{{- fail "upstream.host must not include a scheme: the credentials file is keyed by host alone" -}}
{{- end -}}
{{- end -}}
