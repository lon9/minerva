{{- define "valkey.require" -}}
{{- if not .value -}}
{{- fail (printf "%s is required" .name) -}}
{{- end -}}
{{- end -}}
{{- define "valkey.validate" -}}
{{- range $name, $value := dict "image.repository" .Values.image.repository "image.tag" .Values.image.tag -}}
{{- include "valkey.require" (dict "name" $name "value" $value) -}}
{{- end -}}
{{- range $i, $u := .Values.auth.users -}}
{{- range $field := list "name" "passwordSecretName" "keys" "commands" -}}
{{- include "valkey.require" (dict "name" (printf "auth.users[%d].%s" $i $field) "value" (get $u $field)) -}}
{{- end -}}
{{- end -}}
{{- end -}}
