{{/* SPDX-License-Identifier: Elastic-2.0 */}}

{{/*
The app, docs and landing page each run static-server with their own image and host.
Argument: dict "root" . "component" "docs" "values" .Values.docs
*/}}
{{- define "windkraft.site.deployment" -}}
{{- $ctx := dict "root" .root "component" .component }}
{{- $values := .values }}
apiVersion: apps/v1
kind: Deployment
metadata:
  name: {{ include "windkraft.componentName" $ctx }}
  labels:
    {{- include "windkraft.labels" $ctx | nindent 4 }}
  {{- with include "windkraft.annotations" (dict "root" .root) }}
  {{- . | nindent 2 }}
  {{- end }}
spec:
  replicas: {{ $values.replicaCount }}
  selector:
    matchLabels:
      {{- include "windkraft.selectorLabels" $ctx | nindent 6 }}
  template:
    metadata:
      {{- with include "windkraft.annotations" (dict "root" .root "extra" $values.podAnnotations) }}
      {{- . | nindent 6 }}
      {{- end }}
      labels:
        {{- include "windkraft.labels" (dict "root" .root "component" .component "extra" $values.podLabels) | nindent 8 }}
    spec:
      {{- with .root.Values.imagePullSecrets }}
      imagePullSecrets:
        {{- toYaml . | nindent 8 }}
      {{- end }}
      serviceAccountName: {{ include "windkraft.serviceAccountName" (dict "root" .root "component" .component "values" $values) }}
      automountServiceAccountToken: false
      terminationGracePeriodSeconds: {{ add 30 (int $values.preStopSleepSeconds) }}
      {{- with include "windkraft.podSecurityContext" $values }}
      securityContext:
        {{- . | nindent 8 }}
      {{- end }}
      containers:
        - name: {{ .component }}
          image: {{ include "windkraft.image" (dict "root" .root "repository" $values.imageRepository "tag" $values.imageTag "digest" $values.imageDigest) | quote }}
          imagePullPolicy: {{ $values.imagePullPolicy }}
          {{- with include "windkraft.securityContext" $values }}
          securityContext:
            {{- . | nindent 12 }}
          {{- end }}
          ports:
            - name: http
              containerPort: 3000
              protocol: TCP
            - name: metrics
              containerPort: 9091
              protocol: TCP
          env:
            {{- include "windkraft.staticListenEnv" .root | nindent 12 }}
            {{- with include "windkraft.publicUrlEnv" $values }}
            {{- . | nindent 12 }}
            {{- end }}
            {{- if eq .component "app" }}
            - name: STATIC_SERVER_VAR_API_URL
              value: {{ default (include "windkraft.publicApiUrl" .root) $values.apiUrl | quote }}
            {{- with include "windkraft.docsUrl" .root }}
            - name: STATIC_SERVER_VAR_DOCS_URL
              value: {{ . | quote }}
            {{- end }}
            {{- end }}
            {{- with include "windkraft.legalEnv" (dict "root" .root "component" .component) }}
            {{- . | nindent 12 }}
            {{- end }}
            {{- if eq .component "docs" }}
            {{- /* The "try it" page of the API reference calls the API from the browser, so its origin is part of the policy. */}}
            {{- with include "windkraft.siteApiUrl" (dict "root" .root "value" $values.apiUrl) }}
            - name: STATIC_SERVER_VAR_API_URL
              value: {{ . | quote }}
            {{- end }}
            {{- end }}
            {{- if eq .component "landing" }}
            {{- with default (include "windkraft.docsUrl" .root) $values.docsUrl }}
            - name: STATIC_SERVER_VAR_DOCS_URL
              value: {{ . | quote }}
            {{- end }}
            {{- with $values.repositoryUrl }}
            - name: STATIC_SERVER_VAR_REPOSITORY_URL
              value: {{ . | quote }}
            {{- end }}
            {{- with include "windkraft.landingLegalEnv" $values }}
            {{- . | nindent 12 }}
            {{- end }}
            {{- end }}
            - name: STATIC_SERVER_BEHIND_TLS_PROXY
              value: {{ $values.behindTlsProxy | quote }}
            - name: STATIC_SERVER_LOG_LEVEL
              value: {{ $values.logLevel | quote }}
            {{- with $values.extraEnv }}
            {{- include "windkraft.checkSiteExtraEnv" . }}
            {{- toYaml . | nindent 12 }}
            {{- end }}
          lifecycle:
            preStop:
              sleep:
                seconds: {{ $values.preStopSleepSeconds }}
          livenessProbe:
            httpGet:
              path: /healthz
              port: http
            periodSeconds: 10
            timeoutSeconds: 3
            failureThreshold: 3
          readinessProbe:
            httpGet:
              path: /healthz
              port: http
            periodSeconds: 5
            timeoutSeconds: 3
            failureThreshold: 3
          {{- with $values.resources }}
          resources:
            {{- toYaml . | nindent 12 }}
          {{- end }}
          {{- with $values.extraVolumeMounts }}
          volumeMounts:
            {{- toYaml . | nindent 12 }}
          {{- end }}
      {{- with $values.extraVolumes }}
      volumes:
        {{- toYaml . | nindent 8 }}
      {{- end }}
      {{- with $values.nodeSelector }}
      nodeSelector:
        {{- toYaml . | nindent 8 }}
      {{- end }}
      {{- with $values.affinity }}
      affinity:
        {{- toYaml . | nindent 8 }}
      {{- end }}
      {{- with $values.tolerations }}
      tolerations:
        {{- toYaml . | nindent 8 }}
      {{- end }}
{{- end }}

{{/* The ServiceAccount, when the component asks for one. Argument as for the Deployment. */}}
{{- define "windkraft.site.serviceaccount" -}}
{{- if .values.serviceAccountCreate }}
{{- $ctx := dict "root" .root "component" .component }}
apiVersion: v1
kind: ServiceAccount
metadata:
  name: {{ include "windkraft.serviceAccountName" . }}
  labels:
    {{- include "windkraft.labels" $ctx | nindent 4 }}
  {{- with include "windkraft.annotations" (dict "root" .root "extra" .values.serviceAccountAnnotations) }}
  {{- . | nindent 2 }}
  {{- end }}
automountServiceAccountToken: false
{{- end }}
{{- end }}

{{/* The HTTP Service. Argument as for the Deployment. */}}
{{- define "windkraft.site.service" -}}
{{- $ctx := dict "root" .root "component" .component }}
apiVersion: v1
kind: Service
metadata:
  name: {{ include "windkraft.componentName" $ctx }}
  labels:
    {{- include "windkraft.labels" (dict "root" .root "component" .component "service" "http") | nindent 4 }}
  {{- with include "windkraft.annotations" (dict "root" .root) }}
  {{- . | nindent 2 }}
  {{- end }}
spec:
  type: {{ .root.Values.serviceType }}
  selector:
    {{- include "windkraft.selectorLabels" $ctx | nindent 4 }}
  ports:
    - name: http
      port: 3000
      targetPort: http
      protocol: TCP
{{- end }}

{{- /* The metrics port has its own Service, so an operator who publishes the HTTP Service never publishes it. */}}
{{- define "windkraft.site.metricsService" -}}
{{- $ctx := dict "root" .root "component" .component }}
apiVersion: v1
kind: Service
metadata:
  name: {{ include "windkraft.componentName" (dict "root" .root "component" (printf "%s-metrics" .component)) }}
  labels:
    {{- include "windkraft.labels" (dict "root" .root "component" .component "service" "metrics") | nindent 4 }}
  {{- with include "windkraft.annotations" (dict "root" .root) }}
  {{- . | nindent 2 }}
  {{- end }}
spec:
  type: ClusterIP
  selector:
    {{- include "windkraft.selectorLabels" $ctx | nindent 4 }}
  ports:
    - name: metrics
      port: 9091
      targetPort: metrics
      protocol: TCP
{{- end }}

{{/* The Ingress, when the chart creates Ingresses and the component has a host. Argument as for the Deployment. */}}
{{- define "windkraft.site.ingress" -}}
{{- if and .root.Values.ingressEnabled .values.ingressHost }}
{{- $ctx := dict "root" .root "component" .component }}
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata:
  name: {{ include "windkraft.componentName" $ctx }}
  labels:
    {{- include "windkraft.labels" $ctx | nindent 4 }}
  {{- with include "windkraft.annotations" (dict "root" .root "common" .root.Values.ingressAnnotations "extra" .values.ingressAnnotations) }}
  {{- . | nindent 2 }}
  {{- end }}
spec:
  {{- with .root.Values.ingressClassName }}
  ingressClassName: {{ . }}
  {{- end }}
  {{- with .values.ingressTlsSecret }}
  tls:
    - hosts:
        - {{ $.values.ingressHost | quote }}
      secretName: {{ . }}
  {{- end }}
  rules:
    - host: {{ .values.ingressHost | quote }}
      http:
        paths:
          - path: {{ include "windkraft.rulePath" .values.ingressPath }}
            pathType: Prefix
            backend:
              service:
                name: {{ include "windkraft.componentName" $ctx }}
                port:
                  name: http
{{- end }}
{{- end }}

{{/* The HTTPRoute, when the chart creates HTTPRoutes and the component has a host. Argument as for the Deployment. */}}
{{- define "windkraft.site.httproute" -}}
{{- if and .root.Values.httpRouteEnabled .values.ingressHost }}
{{- $ctx := dict "root" .root "component" .component }}
apiVersion: gateway.networking.k8s.io/v1
kind: HTTPRoute
metadata:
  name: {{ include "windkraft.componentName" $ctx }}
  labels:
    {{- include "windkraft.labels" $ctx | nindent 4 }}
  {{- with include "windkraft.annotations" (dict "root" .root) }}
  {{- . | nindent 2 }}
  {{- end }}
spec:
  {{- with .root.Values.httpRouteParentRefs }}
  parentRefs:
    {{- toYaml . | nindent 4 }}
  {{- end }}
  hostnames:
    - {{ .values.ingressHost | quote }}
  rules:
    - matches:
        - path:
            type: PathPrefix
            value: {{ include "windkraft.rulePath" .values.ingressPath }}
      backendRefs:
        - name: {{ include "windkraft.componentName" $ctx }}
          port: 3000
{{- end }}
{{- end }}

{{/* The NetworkPolicy, when the chart creates them. Argument as for the Deployment. */}}
{{- define "windkraft.site.networkpolicy" -}}
{{- if .root.Values.networkPolicyEnabled }}
{{- $ctx := dict "root" .root "component" .component }}
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: {{ include "windkraft.componentName" $ctx }}
  labels:
    {{- include "windkraft.labels" $ctx | nindent 4 }}
  {{- with include "windkraft.annotations" (dict "root" .root) }}
  {{- . | nindent 2 }}
  {{- end }}
spec:
  podSelector:
    matchLabels:
      {{- include "windkraft.selectorLabels" $ctx | nindent 6 }}
  policyTypes:
    - Ingress
  ingress:
    # The pod of `helm test` reaches the HTTP port.
    - ports:
        - port: http
          protocol: TCP
      from:
        - podSelector:
            matchLabels:
              app.kubernetes.io/name: {{ include "windkraft.name" .root | quote }}
              app.kubernetes.io/instance: {{ .root.Release.Name | quote }}
              app.kubernetes.io/component: test
    - ports:
        - port: http
          protocol: TCP
      {{- with .root.Values.networkPolicyIngressFrom }}
      from:
        {{- toYaml . | nindent 8 }}
      {{- end }}
    {{- with .root.Values.networkPolicyMetricsFrom }}
    - ports:
        - port: metrics
          protocol: TCP
      from:
        {{- toYaml . | nindent 8 }}
    {{- end }}
{{- end }}
{{- end }}

{{/* The PodDisruptionBudget, when the chart creates them. Argument as for the Deployment. */}}
{{- define "windkraft.site.pdb" -}}
{{- if .root.Values.podDisruptionBudgetEnabled }}
{{- $ctx := dict "root" .root "component" .component }}
apiVersion: policy/v1
kind: PodDisruptionBudget
metadata:
  name: {{ include "windkraft.componentName" $ctx }}
  labels:
    {{- include "windkraft.labels" $ctx | nindent 4 }}
  {{- with include "windkraft.annotations" (dict "root" .root) }}
  {{- . | nindent 2 }}
  {{- end }}
spec:
  maxUnavailable: {{ .root.Values.podDisruptionBudgetMaxUnavailable }}
  selector:
    matchLabels:
      {{- include "windkraft.selectorLabels" $ctx | nindent 6 }}
{{- end }}
{{- end }}

{{/* The ServiceMonitor, when the chart creates them. Argument as for the Deployment. */}}
{{- define "windkraft.site.servicemonitor" -}}
{{- if .root.Values.serviceMonitorEnabled }}
{{- $ctx := dict "root" .root "component" .component }}
apiVersion: monitoring.coreos.com/v1
kind: ServiceMonitor
metadata:
  name: {{ include "windkraft.componentName" $ctx }}
  labels:
    {{- include "windkraft.labels" (dict "root" .root "component" .component "extra" .root.Values.serviceMonitorLabels) | nindent 4 }}
  {{- with include "windkraft.annotations" (dict "root" .root) }}
  {{- . | nindent 2 }}
  {{- end }}
spec:
  selector:
    matchLabels:
      {{- include "windkraft.selectorLabels" $ctx | nindent 6 }}
      windkraft.dev/role: metrics
  endpoints:
    - port: metrics
      path: /metrics
      interval: {{ .root.Values.serviceMonitorInterval }}
{{- end }}
{{- end }}

{{/* The site components that are turned on, as a list of component names. */}}
{{- define "windkraft.site.enabled" -}}
{{- $enabled := list }}
{{- range $name := list "docs" "landing" }}
{{- if (index $.Values $name).enabled }}{{ $enabled = append $enabled $name }}{{ end }}
{{- end }}
{{- join "," $enabled -}}
{{- end }}

{{/* The address of the documentation site, for the link of the app. A value of the app wins. */}}
{{- define "windkraft.docsUrl" -}}
{{- if .Values.app.docsUrl -}}
{{- .Values.app.docsUrl -}}
{{- else if .Values.docs.enabled -}}
{{- include "windkraft.componentUrl" .Values.docs -}}
{{- end -}}
{{- end }}
