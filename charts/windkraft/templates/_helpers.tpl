{{/* SPDX-License-Identifier: Elastic-2.0 */}}

{{- define "windkraft.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" }}
{{- end }}

{{- define "windkraft.fullname" -}}
{{- if .Values.fullnameOverride }}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- $name := default .Chart.Name .Values.nameOverride }}
{{- if contains $name .Release.Name }}
{{- .Release.Name | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" }}
{{- end }}
{{- end }}
{{- end }}

{{- define "windkraft.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/* The name of a component resource, at most 63 characters whatever the component. Argument: dict "root" . "component" "api" */}}
{{- define "windkraft.componentName" -}}
{{- $room := sub 62 (len .component) | int }}
{{- printf "%s-%s" (include "windkraft.fullname" .root | trunc $room | trimSuffix "-") .component }}
{{- end }}

{{/* Selector labels. Argument: dict "root" . "component" "api" */}}
{{- define "windkraft.selectorLabels" -}}
app.kubernetes.io/name: {{ include "windkraft.name" .root | quote }}
app.kubernetes.io/instance: {{ .root.Release.Name | quote }}
app.kubernetes.io/component: {{ .component | quote }}
{{- end }}

{{/* Copy in order so an empty string overrides an earlier value without changing the inputs. */}}
{{- define "windkraft.mergeMaps" -}}
{{- $merged := dict }}
{{- range . }}
  {{- range $key, $value := . }}
    {{- $_ := set $merged $key $value }}
  {{- end }}
{{- end }}
{{- with $merged }}{{ toYaml . }}{{ end }}
{{- end }}

{{- define "windkraft.labels" -}}
{{- $shared := .root.Values.additionalLabels }}
{{- $chart := include "windkraft.chartLabels" . | fromYaml }}
{{- if .service }}
  {{- $shared = omit $shared "windkraft.dev/role" }}
  {{- if eq .service "metrics" }}{{ $_ := set $chart "windkraft.dev/role" "metrics" }}{{ end }}
{{- end }}
{{- include "windkraft.mergeMaps" (list $shared .extra $chart) }}
{{- end }}

{{- define "windkraft.annotations" -}}
{{- with include "windkraft.mergeMaps" (list .root.Values.additionalAnnotations .common .extra .owned) }}
annotations:
  {{- . | nindent 2 }}
{{- end }}
{{- end }}

{{/* Chart labels. Argument: dict "root" . "component" "api" */}}
{{- define "windkraft.chartLabels" -}}
helm.sh/chart: {{ include "windkraft.chart" .root | quote }}
{{ include "windkraft.selectorLabels" . }}
app.kubernetes.io/version: {{ .root.Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .root.Release.Service | quote }}
{{- end }}

{{/* The image reference. Argument: dict "root" . "repository" "" "tag" "" "digest" "" */}}
{{- define "windkraft.image" -}}
{{- if .digest -}}
{{ .repository }}@{{ .digest }}
{{- else -}}
{{ .repository }}:{{ default .root.Chart.AppVersion .tag }}
{{- end -}}
{{- end }}

{{/* The name of the ServiceAccount. Argument: dict "root" . "component" "api" "values" .Values.api */}}
{{- define "windkraft.serviceAccountName" -}}
{{- if .values.serviceAccountCreate -}}
{{- default (include "windkraft.componentName" (dict "root" .root "component" .component)) .values.serviceAccountName }}
{{- else -}}
{{- default "default" .values.serviceAccountName }}
{{- end -}}
{{- end }}

{{/* The path prefix of a component without a trailing slash: empty for the root. Argument: the value of ingressPath. */}}
{{- define "windkraft.path" -}}
{{- trimSuffix "/" (default "" .) -}}
{{- end }}

{{/* The path of an Ingress or HTTPRoute rule: `/` for the root. Argument: the value of ingressPath. */}}
{{- define "windkraft.rulePath" -}}
{{- default "/" (include "windkraft.path" .) -}}
{{- end }}

{{/* The public address of a component: https, its host and its path. Empty without a host. Argument: the block of values of the component. */}}
{{- define "windkraft.componentUrl" -}}
{{- if .ingressHost -}}
{{- printf "https://%s%s" .ingressHost (include "windkraft.path" .ingressPath) -}}
{{- end -}}
{{- end }}

{{/* The public URL of the API, with its path prefix when it has one. */}}
{{- define "windkraft.publicApiUrl" -}}
{{- if .Values.api.publicUrl -}}
{{- .Values.api.publicUrl -}}
{{- else -}}
{{- required "set api.publicUrl or api.ingressHost" (include "windkraft.componentUrl" .Values.api) -}}
{{- end -}}
{{- end }}

{{/* The public URL of the app, for the settings of the sites. Empty without a host. */}}
{{- define "windkraft.appUrl" -}}
{{- include "windkraft.componentUrl" .Values.app -}}
{{- end }}

{{/* The public URL of the API for a site that calls it from the browser: the value, else the public URL of the API, else empty. Never fails. Argument: the value of the component. */}}
{{- define "windkraft.siteApiUrl" -}}
{{- if .value -}}
{{- .value -}}
{{- else if .root.Values.api.publicUrl -}}
{{- .root.Values.api.publicUrl -}}
{{- else -}}
{{- include "windkraft.componentUrl" .root.Values.api -}}
{{- end -}}
{{- end }}

{{/* The environment variable with the public address of a component, which static-server needs. Argument: the block of values. Nothing without a host. */}}
{{- define "windkraft.publicUrlEnv" -}}
{{- with include "windkraft.componentUrl" . }}
- name: STATIC_SERVER_PUBLIC_URL
  value: {{ . | quote }}
{{- end }}
{{- end }}

{{/*
The listen addresses of static-server. The metrics endpoint binds all addresses of the pod, because its Service
reaches it through the pod address. It has its own Service and the chart never puts it on the HTTP Service.
*/}}
{{- define "windkraft.staticListenEnv" -}}
- name: STATIC_SERVER_LISTEN_ADDR
  value: ":3000"
- name: STATIC_SERVER_METRICS_LISTEN_ADDR
  value: "0.0.0.0:9091"
{{- end }}

{{/*
Fails when extraEnv of a site still uses a name of the old file server (`WINDKRAFT_APP_*`). static-server ignores
the name, so the setting would be lost without a message. Argument: the list.
*/}}
{{- define "windkraft.checkSiteExtraEnv" -}}
{{- range . }}
{{- if hasPrefix "WINDKRAFT_APP_" .name }}
{{- fail (printf "extraEnv: %s is a name of the old file server. static-server reads STATIC_SERVER_* (see the page \"Install with Helm\")" .name) }}
{{- end }}
{{- end }}
{{- end }}

{{/* The allowed origins, comma separated. */}}
{{- define "windkraft.allowedOrigins" -}}
{{- if .Values.api.allowedOrigins -}}
{{- join "," .Values.api.allowedOrigins -}}
{{- else -}}
{{- printf "https://%s" (required "set api.allowedOrigins or app.ingressHost" .Values.app.ingressHost) -}}
{{- end -}}
{{- end }}

{{/* The allowed hosts, comma separated. */}}
{{- define "windkraft.allowedHosts" -}}
{{- if .Values.api.allowedHosts -}}
{{- join "," .Values.api.allowedHosts -}}
{{- else -}}
{{- required "set api.allowedHosts or api.ingressHost" .Values.api.ingressHost -}}
{{- end -}}
{{- end }}

{{/* The image of the test pod for the sites: repository, tag and digest. Argument: the value `testImage`. */}}
{{- define "windkraft.testImage" -}}
{{- if .digest -}}
{{- printf "%s:%s@%s" .repository .tag .digest -}}
{{- else -}}
{{- printf "%s:%s" .repository .tag -}}
{{- end -}}
{{- end }}

{{/*
Seconds a pod gets to stop: the drain delay, then up to 25 seconds for requests, 10 to close the
server and 8 to send the metrics over OTLP, and a margin.
*/}}
{{- define "windkraft.terminationGracePeriod" -}}
{{- add (int .Values.api.shutdownDrainSeconds) 45 -}}
{{- end }}

{{/* Fails when nobody may sign in. */}}
{{- define "windkraft.requireAllowList" -}}
{{- if and (not .Values.api.allowedLogins) (not .Values.api.allowedGithubIds) -}}
{{- fail "set api.allowedLogins or api.allowedGithubIds: without one of them nobody can sign in" -}}
{{- end -}}
{{- end }}

{{/*
The address of the landing page when it has an imprint and a privacy page with text: it is deployed, has a
host and names the operator. Else empty.
*/}}
{{- define "windkraft.legalPagesUrl" -}}
{{- $landing := .Values.landing -}}
{{- with $landing.operator -}}
{{- if and $landing.enabled .name .street .postalCode .city .email -}}
{{- include "windkraft.componentUrl" $landing -}}
{{- end -}}
{{- end -}}
{{- end }}

{{/*
The links to the imprint and the privacy policy for static-server of the app, the documentation and the
landing page. The documentation and the landing page link the pages of the landing page when it has them. The
app always links the addresses of `legal`. An empty address gives no variable, so the page shows no link.
Argument: a dict with the chart root and the component name.
*/}}
{{- define "windkraft.legalEnv" -}}
{{- $imprint := .root.Values.legal.imprintUrl -}}
{{- $privacy := .root.Values.legal.privacyUrl -}}
{{- if ne .component "app" -}}
{{- with include "windkraft.legalPagesUrl" .root -}}
{{- $imprint = printf "%s/imprint" . -}}
{{- $privacy = printf "%s/privacy" . -}}
{{- end -}}
{{- end -}}
{{- with $imprint }}
- name: STATIC_SERVER_VAR_IMPRINT_URL
  value: {{ . | quote }}
{{- end }}
{{- with $privacy }}
- name: STATIC_SERVER_VAR_PRIVACY_URL
  value: {{ . | quote }}
{{- end }}
{{- end }}

{{/* The settings of the imprint and the privacy page of the landing page. Only a nonempty text turns a block on. Argument: the block of values. */}}
{{- define "windkraft.landingLegalEnv" -}}
{{- $values := . -}}
{{- range $key := list "privacySelfHosting" "privacyHetznerHosting" "privacyCloudflare" }}
{{- if index $values $key }}
- name: STATIC_SERVER_VAR_{{ $key | snakecase | upper }}
  value: "true"
{{- end }}
{{- end }}
{{- range $field, $value := .operator }}
{{- with $value }}
- name: STATIC_SERVER_VAR_OPERATOR_{{ $field | snakecase | upper }}
  value: {{ . | quote }}
{{- end }}
{{- end }}
{{- end }}

{{/* The database environment variable, shared by the server and the migration. */}}
{{- define "windkraft.databaseEnv" -}}
- name: WINDKRAFT_DATABASE_URL
  valueFrom:
    secretKeyRef:
      name: {{ required "set api.databaseUrlSecretName" .Values.api.databaseUrlSecretName }}
      key: {{ .Values.api.databaseUrlSecretKey }}
{{- end }}

{{/* The ID and the private key of the checks App, shared by the server and the migration. Empty without an ID. */}}
{{- define "windkraft.checksAppEnv" -}}
{{- with .Values.api.githubChecksAppId -}}
- name: WINDKRAFT_GITHUB_CHECKS_APP_ID
  value: {{ . | quote }}
- name: WINDKRAFT_GITHUB_CHECKS_APP_PRIVATE_KEY
  valueFrom:
    secretKeyRef:
      name: {{ required "set api.githubChecksAppSecretName" $.Values.api.githubChecksAppSecretName }}
      key: {{ $.Values.api.githubChecksAppPrivateKeyKey }}
{{- end }}
{{- end }}

{{/*
The limits of a session, shared by the server and the migration. They go together: the server refuses an idle
timeout above the lifetime, and the default of one can contradict the value of the other. Empty without both.
*/}}
{{- define "windkraft.sessionEnv" -}}
{{- with .Values.api.sessionLifetime }}
- name: WINDKRAFT_SESSION_LIFETIME
  value: {{ . | quote }}
{{- end }}
{{- with .Values.api.sessionIdleTimeout }}
- name: WINDKRAFT_SESSION_IDLE_TIMEOUT
  value: {{ . | quote }}
{{- end }}
{{- end }}

{{/* The label of the instance, shared by the server and the migration. Empty without one. */}}
{{- define "windkraft.instanceLabelEnv" -}}
{{- with .Values.api.instanceLabel -}}
- name: WINDKRAFT_INSTANCE_LABEL
  value: {{ . | quote }}
{{- end }}
{{- end }}

{{/*
The security context of a pod. With `hardeningEnabled` the fixed hardened context, else the value `podSecurityContext`.
The result is empty when that value is empty. Argument: the block of values of the component.
*/}}
{{- define "windkraft.podSecurityContext" -}}
{{- if .hardeningEnabled -}}
fsGroup: 65532
runAsGroup: 65532
runAsNonRoot: true
runAsUser: 65532
seccompProfile:
  type: RuntimeDefault
{{- else if .podSecurityContext -}}
{{ toYaml .podSecurityContext }}
{{- end -}}
{{- end }}

{{/*
The security context of a container. With `hardeningEnabled` the fixed hardened context, else the value `securityContext`.
The result is empty when that value is empty. Argument: the block of values of the component.
*/}}
{{- define "windkraft.securityContext" -}}
{{- if .hardeningEnabled -}}
allowPrivilegeEscalation: false
capabilities:
  drop:
  - ALL
readOnlyRootFilesystem: true
{{- else if .securityContext -}}
{{ toYaml .securityContext }}
{{- end -}}
{{- end }}
