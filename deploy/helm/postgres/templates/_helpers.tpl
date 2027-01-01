{{- define "postgres.require" -}}
{{- if not .value -}}
{{- fail (printf "%s is required" .name) -}}
{{- end -}}
{{- end -}}

{{- define "postgres.validate" -}}
{{- range $name, $value := dict "imageName" .Values.imageName "storage.size" .Values.storage.size "storage.storageClassName" .Values.storage.storageClassName -}}
{{- include "postgres.require" (dict "name" $name "value" $value) -}}
{{- end -}}
{{- if .Values.backup.enabled -}}
{{- range $name, $value := dict "backup.endpointURL" (include "postgres.s3Endpoint" (dict "value" .Values.backup.endpointURL "root" .)) "backup.bucket" .Values.backup.bucket "backup.credentialsSecret" .Values.backup.credentialsSecret -}}
{{- include "postgres.require" (dict "name" $name "value" $value) -}}
{{- end -}}
{{- end -}}
{{- if .Values.recovery.enabled -}}
{{- if not .Values.backup.enabled -}}
{{- fail "recovery.enabled needs backup.enabled: the recovery reads the backup ObjectStore" -}}
{{- end -}}
{{- include "postgres.require" (dict "name" "recovery.serverName" "value" .Values.recovery.serverName) -}}
{{- if eq .Values.recovery.serverName (.Values.backup.serverName | default .Values.clusterName) -}}
{{- fail "backup.serverName must differ from recovery.serverName: the restored cluster must not archive into the archive it restores from" -}}
{{- end -}}
{{- end -}}
{{- if not (has .Values.podAntiAffinity (list "preferred" "required")) -}}
{{- fail (printf "podAntiAffinity must be preferred or required, got %q" (toString .Values.podAntiAffinity)) -}}
{{- end -}}
{{- if lt (int .Values.instances) 1 -}}
{{- fail "instances must be at least 1" -}}
{{- end -}}
{{- if and .Values.pooler.enabled (not (has .Values.pooler.poolMode (list "session" "transaction"))) -}}
{{- fail "pooler.poolMode must be session or transaction" -}}
{{- end -}}
{{- range .Values.databases -}}
{{- include "postgres.require" (dict "name" "databases[].name" "value" .name) -}}
{{- end -}}
{{- end -}}

{{- define "postgres.grantsName" -}}
{{- printf "%s-db-grants" .Values.clusterName -}}
{{- end -}}

{{- define "postgres.poolerName" -}}
{{- printf "%s-pooler-rw" .Values.clusterName -}}
{{- end -}}

{{/* Transaction-mode pooler for services that use neither LISTEN nor session-level locks. */}}
{{- define "postgres.txPoolerName" -}}
{{- printf "%s-pooler-tx-rw" .Values.clusterName -}}
{{- end -}}

{{/* Effective internal S3 endpoint: the chart's own value wins; otherwise the shared
     global.storage.internalS3Endpoint (one place to repoint every consumer, e.g. at a
     separate Storage cluster). Call with (dict "value" <own value> "root" $). */}}
{{- define "postgres.s3Endpoint" -}}
{{- $g := .root.Values.global | default dict -}}
{{- .value | default (dig "storage" "internalS3Endpoint" "" $g) -}}
{{- end -}}

{{/* PgBouncer drops a peer whose node died after about 35 s. With the kernel's defaults it kept it for
some 15 minutes. In session mode a dead client holds a server connection, and a live client stays tied
to a dead server. The keepalive only covers a connection with nothing in flight; a query already sent to
the dead server needs tcp_user_timeout (milliseconds). */}}
{{- define "postgres.poolerKeepalive" -}}
tcp_keepalive: "1"
tcp_keepidle: "20"
tcp_keepintvl: "5"
tcp_keepcnt: "3"
tcp_user_timeout: "35000"
{{- end }}

{{/* Who may reach a pooler: the listed clients on 5432, and Prometheus on PgBouncer's exporter (PlatformPostgresPoolerWaiting). */}}
{{- define "postgres.poolerIngress" -}}
{{- $np := .Values.networkPolicy -}}
{{- if or $np.clientFrom $np.prometheusNamespace -}}
ingress:
  {{- with $np.clientFrom }}
  - from:
      {{- toYaml . | nindent 6 }}
    ports:
      - {port: 5432}
  {{- end }}
  {{- with $np.prometheusNamespace }}
  - from:
      - namespaceSelector:
          matchLabels:
            kubernetes.io/metadata.name: {{ . | quote }}
    ports:
      - {port: 9127}
  {{- end }}
{{- else -}}
ingress: []
{{- end }}
{{- end -}}
