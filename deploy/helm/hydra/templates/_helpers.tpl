{{/* Fails with a message naming the value, for values `required` cannot judge. */}}
{{- define "hydra.requireNonEmpty" -}}
{{- if not .value -}}
{{- fail (printf "%s is required" .name) -}}
{{- end -}}
{{- end -}}

{{- define "hydra.image" -}}
{{ .Values.image.repository }}:{{ .Values.image.tag }}
{{- end -}}

{{- define "hydra.validate" -}}
{{- $d := .Values.database.dsnSecretRef -}}
{{- $s := .Values.systemSecretRef -}}
{{- range $name, $value := dict "database.dsnSecretRef.name" $d.name "database.dsnSecretRef.key" $d.key "systemSecretRef.name" $s.name "systemSecretRef.key" $s.key "urls.issuer" .Values.urls.issuer "urls.login" .Values.urls.login "urls.consent" .Values.urls.consent "urls.logout" .Values.urls.logout "urls.deviceVerification" .Values.urls.deviceVerification "urls.deviceSuccess" .Values.urls.deviceSuccess "tokenHookURL" .Values.tokenHookURL "tlsTermination.allowFromCIDRs" .Values.tlsTermination.allowFromCIDRs -}}
{{- include "hydra.requireNonEmpty" (dict "name" $name "value" $value) -}}
{{- end -}}
{{- end -}}

{{/* Pod/container security shared by every Hydra pod. */}}
{{- define "hydra.podSecurityContext" -}}
runAsNonRoot: true
runAsUser: {{ .Values.image.runAsUser }}
seccompProfile:
  type: RuntimeDefault
{{- end -}}

{{- define "hydra.containerSecurityContext" -}}
allowPrivilegeEscalation: false
readOnlyRootFilesystem: true
capabilities:
  drop: [ALL]
{{- end -}}

{{/* The DSN env shared by the serving pods and the migrate Job. */}}
{{- define "hydra.dsnEnv" -}}
- name: DSN
  valueFrom:
    secretKeyRef:
      name: {{ .Values.database.dsnSecretRef.name | quote }}
      key: {{ .Values.database.dsnSecretRef.key | quote }}
{{- end -}}

{{/* The migrate Job's DSN: migrationJob.dsnSecretRef when set (a session-mode connection, since
`hydra migrate sql` takes a session advisory lock), else the serving Pods' database.dsnSecretRef. */}}
{{- define "hydra.migrateDsnEnv" -}}
{{- $m := .Values.migrationJob.dsnSecretRef | default dict -}}
- name: DSN
  valueFrom:
    secretKeyRef:
      name: {{ default .Values.database.dsnSecretRef.name $m.name | quote }}
      key: {{ default .Values.database.dsnSecretRef.key $m.key | quote }}
{{- end -}}
