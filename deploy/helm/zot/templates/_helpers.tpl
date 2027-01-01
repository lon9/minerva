{{/* Fails with a message naming the value, for values `required` cannot judge. */}}
{{- define "zot.requireNonEmpty" -}}
{{- if not .value -}}
{{- fail (printf "%s is required" .name) -}}
{{- end -}}
{{- end -}}

{{/* Loopback endpoint of the credential sidecar; zot's default AWS chain reads it. */}}
{{- define "zot.credentialsPort" -}}8080{{- end -}}

{{/* Validates every value that has no usable default. */}}
{{- define "zot.validate" -}}
{{- $s := .Values.credentialsSidecar -}}
{{- range $name, $value := dict "image.repository" .Values.image.repository "image.tag" .Values.image.tag "credentialsSidecar.image.repository" $s.image.repository "credentialsSidecar.image.tag" $s.image.tag "credentialsSidecar.storagePlatformAdminAddr" $s.storagePlatformAdminAddr "credentialsSidecar.hydra.tokenURL" $s.hydra.tokenURL "token.realm" .Values.token.realm "token.service" .Values.token.service "s3.regionEndpoint" (include "zot.s3Endpoint" (dict "value" .Values.s3.regionEndpoint "root" .)) -}}
{{- include "zot.requireNonEmpty" (dict "name" $name "value" $value) -}}
{{- end -}}
{{- if gt (int .Values.replicas) 1 -}}
{{- if ne (len .Values.cluster.hashKey) 16 -}}
{{- fail "cluster.hashKey must be exactly 16 bytes when replicas > 1" -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{/* Pod template shared by the single-replica Deployment and the multi-replica StatefulSet. */}}
{{- define "zot.podTemplate" -}}
{{- $s := .Values.credentialsSidecar -}}
{{- $port := include "zot.credentialsPort" . -}}
metadata:
  labels:
    app.kubernetes.io/name: zot
spec:
  serviceAccountName: zot
  automountServiceAccountToken: false
  securityContext:
    runAsNonRoot: true
    runAsUser: 65532
    seccompProfile:
      type: RuntimeDefault
  initContainers:
    # Native sidecar: up before zot (startupProbe gates on the first
    # credentials) and kept running for renewal. Needs Kubernetes 1.29+.
    - name: registry-s3-credentials
      image: "{{ $s.image.repository }}:{{ $s.image.tag }}"
      restartPolicy: Always
      env:
        - name: REGISTRY_S3_CREDENTIALS_LISTEN_ADDR
          value: "127.0.0.1:{{ $port }}"
        - name: REGISTRY_S3_CREDENTIALS_STORAGE_PLATFORM_ADMIN_ADDR
          value: {{ $s.storagePlatformAdminAddr | quote }}
        - name: REGISTRY_S3_CREDENTIALS_HYDRA_TOKEN_URL
          value: {{ $s.hydra.tokenURL | quote }}
        - name: REGISTRY_S3_CREDENTIALS_HYDRA_CLIENT_ID
          valueFrom:
            secretKeyRef:
              name: {{ $s.hydra.clientSecretRef.name | quote }}
              key: {{ $s.hydra.clientSecretRef.clientIDKey | quote }}
        - name: REGISTRY_S3_CREDENTIALS_HYDRA_CLIENT_SECRET
          valueFrom:
            secretKeyRef:
              name: {{ $s.hydra.clientSecretRef.name | quote }}
              key: {{ $s.hydra.clientSecretRef.clientSecretKey | quote }}
      startupProbe:
        # exec, not httpGet: the listener is loopback-only, which the kubelet
        # (it probes the Pod IP) cannot reach. Passes once credentials are served.
        exec:
          command: [/registry-s3-credentials, probe]
        periodSeconds: 2
        failureThreshold: 60
      resources:
        {{- toYaml $s.resources | nindent 8 }}
      securityContext:
        allowPrivilegeEscalation: false
        readOnlyRootFilesystem: true
        capabilities:
          drop: [ALL]
  containers:
    - name: zot
      image: "{{ .Values.image.repository }}:{{ .Values.image.tag }}"
      # Keeps serving until Traefik and the nodes drop this Pod (drain_test.go).
      lifecycle: {preStop: {sleep: {seconds: 10}}}
      args: [serve, /etc/zot/config.json]
      env:
        # No accesskey in config.json, so the S3 driver uses the AWS default
        # chain; this provider refetches before expiry. The sidecar takes no
        # token (loopback, same Pod: ADR-0093 Decision 4).
        - name: AWS_CONTAINER_CREDENTIALS_FULL_URI
          value: "http://127.0.0.1:{{ $port }}/credentials"
      ports:
        - name: http
          containerPort: 5000
      readinessProbe:
        # tcpSocket, not httpGet /v2/: that answers 401 without a token and
        # the kubelet would count it as not ready.
        tcpSocket:
          port: http
      resources:
        {{- toYaml .Values.resources | nindent 8 }}
      securityContext:
        allowPrivilegeEscalation: false
        capabilities:
          drop: [ALL]
      volumeMounts:
        - name: config
          mountPath: /etc/zot/config.json
          subPath: config.json
          readOnly: true
        - name: token-cert
          mountPath: /etc/zot/token
          readOnly: true
        - name: state
          mountPath: /var/lib/zot
  volumes:
    - name: config
      configMap:
        name: zot-config
    - name: token-cert
      secret:
        secretName: {{ .Values.tokenCertSecretRef.name | quote }}
    - name: state
      emptyDir: {}
{{- end -}}

{{/* Effective internal S3 endpoint: the chart's own value wins; otherwise the shared
     global.storage.internalS3Endpoint (one place to repoint every consumer, e.g. at a
     separate Storage cluster). Call with (dict "value" <own value> "root" $). */}}
{{- define "zot.s3Endpoint" -}}
{{- $g := .root.Values.global | default dict -}}
{{- .value | default (dig "storage" "internalS3Endpoint" "" $g) -}}
{{- end -}}
