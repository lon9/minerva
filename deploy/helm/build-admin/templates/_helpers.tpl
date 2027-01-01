{{/* Fails with a message naming the value, for values `required` cannot judge (empty list/map). */}}
{{- define "build-admin.requireNonEmpty" -}}
{{- if not .value -}}
{{- fail (printf "%s is required" .name) -}}
{{- end -}}
{{- end -}}

{{/* Effective internal S3 endpoint: the chart's own value wins; otherwise the shared
     global.storage.internalS3Endpoint (one place to repoint every consumer, e.g. at a
     separate Storage cluster). Call with (dict "value" <own value> "root" $). */}}
{{- define "build-admin.s3Endpoint" -}}
{{- $g := .root.Values.global | default dict -}}
{{- .value | default (dig "storage" "internalS3Endpoint" "" $g) -}}
{{- end -}}
