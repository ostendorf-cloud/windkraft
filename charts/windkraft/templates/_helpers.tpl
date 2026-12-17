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
app.kubernetes.io/name: {{ include "windkraft.name" .root }}
app.kubernetes.io/instance: {{ .root.Release.Name }}
app.kubernetes.io/component: {{ .component }}
{{- end }}

{{/* All labels. Argument: dict "root" . "component" "api" */}}
{{- define "windkraft.labels" -}}
helm.sh/chart: {{ include "windkraft.chart" .root }}
{{ include "windkraft.selectorLabels" . }}
app.kubernetes.io/version: {{ .root.Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .root.Release.Service }}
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

{{/* The public URL of the API. */}}
{{- define "windkraft.publicApiUrl" -}}
{{- if .Values.api.publicUrl -}}
{{- .Values.api.publicUrl -}}
{{- else -}}
{{- printf "https://%s" (required "set api.publicUrl or api.ingressHost" .Values.api.ingressHost) -}}
{{- end -}}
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

{{/* Seconds a pod gets to stop: the drain delay, the 25 seconds of the server and a margin. */}}
{{- define "windkraft.terminationGracePeriod" -}}
{{- add (int .Values.api.shutdownDrainSeconds) 30 -}}
{{- end }}

{{/* Fails when nobody may sign in. */}}
{{- define "windkraft.requireAllowList" -}}
{{- if and (not .Values.api.allowedLogins) (not .Values.api.allowedGithubIds) -}}
{{- fail "set api.allowedLogins or api.allowedGithubIds: without one of them nobody can sign in" -}}
{{- end -}}
{{- end }}

{{/*
The links to the imprint and the privacy policy for the file server of the app, the documentation and the
landing page. A value that is empty gives no variable, so the page shows no link.
*/}}
{{- define "windkraft.legalEnv" -}}
{{- with .Values.legal.imprintUrl }}
- name: WINDKRAFT_APP_IMPRINT_URL
  value: {{ . | quote }}
{{- end }}
{{- with .Values.legal.privacyUrl }}
- name: WINDKRAFT_APP_PRIVACY_URL
  value: {{ . | quote }}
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
