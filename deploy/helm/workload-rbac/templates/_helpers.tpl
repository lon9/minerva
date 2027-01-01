{{/*
One RoleBinding / ClusterRoleBinding subject for a Platform service that calls this cluster's
apiserver. Usage: {{ include "workload-rbac.platformSubject" (dict "root" . "name" "application-admin" "namespace" .Values.applicationNamespace) }}

serviceAccount (default): the ServiceAccount in this cluster (a Platform that shares the cluster, or
a dev token minted for it).
oidcUser: the Platform's own ServiceAccount token, trusted by this apiserver's AuthenticationConfiguration
(ADR-0097); the user name is platformIdentity.userPrefix + "system:serviceaccount:<ns>:<sa>".
*/}}
{{- define "workload-rbac.platformSubject" -}}
{{- if eq .root.Values.platformIdentity.mode "oidcUser" -}}
- kind: User
  apiGroup: rbac.authorization.k8s.io
  name: {{ printf "%ssystem:serviceaccount:%s:%s" .root.Values.platformIdentity.userPrefix .namespace .name | quote }}
{{- else -}}
- kind: ServiceAccount
  name: {{ .name }}
  namespace: {{ .namespace }}
{{- end -}}
{{- end -}}

{{/*
The user name the apiserver attributes to a Platform service's ServiceAccount, in either
platformIdentity mode. Usage: {{ include "workload-rbac.platformUser" (dict "root" . "name" "config-admin" "namespace" .Values.configNamespace) }}
*/}}
{{- define "workload-rbac.platformUser" -}}
{{- if eq .root.Values.platformIdentity.mode "oidcUser" -}}
{{- printf "%ssystem:serviceaccount:%s:%s" .root.Values.platformIdentity.userPrefix .namespace .name -}}
{{- else -}}
{{- printf "system:serviceaccount:%s:%s" .namespace .name -}}
{{- end -}}
{{- end -}}
