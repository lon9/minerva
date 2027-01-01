{{/* Keeps the replicas of one StatefulSet on different nodes. Call with
     (dict "mode" .Values.podAntiAffinity "labels" <the StatefulSet's matchLabels>).
     The same file in every chart that replicates its own data (deploy/helm/node_spread_test.go). */}}
{{- define "nats-tenant.podAntiAffinity" -}}
{{- if not (has .mode (list "preferred" "required")) -}}
{{- fail (printf "podAntiAffinity must be preferred or required, got %q" (toString .mode)) -}}
{{- end -}}
podAntiAffinity:
  {{- if eq .mode "required" }}
  requiredDuringSchedulingIgnoredDuringExecution:
    - topologyKey: kubernetes.io/hostname
      labelSelector:
        matchLabels:
          {{- toYaml .labels | nindent 10 }}
  {{- else }}
  preferredDuringSchedulingIgnoredDuringExecution:
    - weight: 100
      podAffinityTerm:
        topologyKey: kubernetes.io/hostname
        labelSelector:
          matchLabels:
            {{- toYaml .labels | nindent 12 }}
  {{- end }}
{{- end -}}
