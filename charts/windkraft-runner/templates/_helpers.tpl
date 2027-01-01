{{/* SPDX-License-Identifier: Elastic-2.0 */}}

{{- define "windkraft-runner.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" }}
{{- end }}

{{- define "windkraft-runner.fullname" -}}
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

{{- define "windkraft-runner.selectorLabels" -}}
app.kubernetes.io/name: {{ include "windkraft-runner.name" . | quote }}
app.kubernetes.io/instance: {{ .Release.Name | quote }}
app.kubernetes.io/component: runner
{{- end }}

{{/* Copy in order so an empty string overrides an earlier value without changing the inputs. */}}
{{- define "windkraft-runner.mergeMaps" -}}
{{- $merged := dict }}
{{- range . }}
  {{- range $key, $value := . }}
    {{- $_ := set $merged $key $value }}
  {{- end }}
{{- end }}
{{- with $merged }}{{ toYaml . }}{{ end }}
{{- end }}

{{- define "windkraft-runner.labels" -}}
{{- $shared := .root.Values.additionalLabels }}
{{- $chart := include "windkraft-runner.chartLabels" .root | fromYaml }}
{{- include "windkraft-runner.mergeMaps" (list $shared .extra $chart) }}
{{- end }}

{{- define "windkraft-runner.annotations" -}}
{{- with include "windkraft-runner.mergeMaps" (list .root.Values.additionalAnnotations .extra .owned) }}
annotations:
  {{- . | nindent 2 }}
{{- end }}
{{- end }}

{{- define "windkraft-runner.chartLabels" -}}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" | quote }}
{{ include "windkraft-runner.selectorLabels" . }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service | quote }}
{{- end }}

{{- define "windkraft-runner.image" -}}
{{- if .Values.imageDigest -}}
{{ .Values.imageRepository }}@{{ .Values.imageDigest }}
{{- else -}}
{{ .Values.imageRepository }}:{{ default .Chart.AppVersion .Values.imageTag }}
{{- end -}}
{{- end }}

{{- define "windkraft-runner.serviceAccountName" -}}
{{- if .Values.serviceAccountCreate -}}
{{- default (include "windkraft-runner.fullname" .) .Values.serviceAccountName }}
{{- else -}}
{{- default "default" .Values.serviceAccountName }}
{{- end -}}
{{- end }}

{{- define "windkraft-runner.claimName" -}}
{{- default (include "windkraft-runner.fullname" .) .Values.persistenceExistingClaim }}
{{- end }}

{{/* The pod passes the Pod Security level restricted. fsGroupChangePolicy: without it every start would open the sign-in files to the group. */}}
{{- define "windkraft-runner.podSecurityContext" -}}
{{- if .Values.hardeningEnabled -}}
runAsNonRoot: true
runAsUser: 65532
runAsGroup: 65532
fsGroup: 65532
fsGroupChangePolicy: OnRootMismatch
seccompProfile:
  type: RuntimeDefault
{{- else if .Values.podSecurityContext -}}
{{ toYaml .Values.podSecurityContext }}
{{- end -}}
{{- end }}

{{- define "windkraft-runner.securityContext" -}}
{{- if .Values.hardeningEnabled -}}
allowPrivilegeEscalation: false
readOnlyRootFilesystem: true
capabilities:
  drop: ["ALL"]
{{- else if .Values.securityContext -}}
{{ toYaml .Values.securityContext }}
{{- end -}}
{{- end }}
