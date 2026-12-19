{{/* SPDX-License-Identifier: Elastic-2.0 */}}

{{/*
A static site component: an image on the base image static-server, with its own manifest and host.
The documentation and the landing page are two. Another site component is a block of values with the same keys as `docs`, and one more
name in the list of `sites.yaml`.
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
spec:
  replicas: {{ $values.replicaCount }}
  selector:
    matchLabels:
      {{- include "windkraft.selectorLabels" $ctx | nindent 6 }}
  template:
    metadata:
      {{- with $values.podAnnotations }}
      annotations:
        {{- toYaml . | nindent 8 }}
      {{- end }}
      labels:
        {{- include "windkraft.labels" $ctx | nindent 8 }}
        {{- with $values.podLabels }}
        {{- toYaml . | nindent 8 }}
        {{- end }}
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
            {{- with include "windkraft.legalEnv" .root }}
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
  {{- with .values.serviceAccountAnnotations }}
  annotations:
    {{- toYaml . | nindent 4 }}
  {{- end }}
automountServiceAccountToken: false
{{- end }}
{{- end }}

{{/* The Service of the HTTP port and the Service of the metrics port. Argument as for the Deployment. */}}
{{- define "windkraft.site.services" -}}
{{- $ctx := dict "root" .root "component" .component }}
apiVersion: v1
kind: Service
metadata:
  name: {{ include "windkraft.componentName" $ctx }}
  labels:
    {{- include "windkraft.labels" $ctx | nindent 4 }}
spec:
  type: {{ .root.Values.serviceType }}
  selector:
    {{- include "windkraft.selectorLabels" $ctx | nindent 4 }}
  ports:
    - name: http
      port: 3000
      targetPort: http
      protocol: TCP
---
{{- /* The metrics port has its own Service, so an operator who publishes the HTTP Service never publishes it. */}}
apiVersion: v1
kind: Service
metadata:
  name: {{ include "windkraft.componentName" (dict "root" .root "component" (printf "%s-metrics" .component)) }}
  labels:
    {{- include "windkraft.labels" $ctx | nindent 4 }}
    windkraft.dev/role: metrics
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
  {{- with include "windkraft.ingressAnnotations" (dict "root" .root "values" .values) }}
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
              app.kubernetes.io/name: {{ include "windkraft.name" .root }}
              app.kubernetes.io/instance: {{ .root.Release.Name }}
              app.kubernetes.io/component: test
    - ports:
        - port: http
          protocol: TCP
      {{- with .root.Values.networkPolicyIngressFrom }}
      from:
        {{- toYaml . | nindent 8 }}
      {{- end }}
    - ports:
        - port: metrics
          protocol: TCP
      {{- with .root.Values.networkPolicyMetricsFrom }}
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
    {{- include "windkraft.labels" $ctx | nindent 4 }}
    {{- with .root.Values.serviceMonitorLabels }}
    {{- toYaml . | nindent 4 }}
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
