{{/* The chart name. */}}
{{- define "static-server.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/* The base of every resource name. */}}
{{- define "static-server.fullname" -}}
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

{{/* The name of a component resource. Argument: dict "root" . "component" "landing" */}}
{{- define "static-server.componentName" -}}
{{- printf "%s-%s" (include "static-server.fullname" .root) .component | trunc 63 | trimSuffix "-" }}
{{- end }}

{{- define "static-server.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/* Argument: dict "root" . "component" "landing" */}}
{{- define "static-server.selectorLabels" -}}
app.kubernetes.io/name: {{ include "static-server.name" .root }}
app.kubernetes.io/instance: {{ .root.Release.Name }}
app.kubernetes.io/component: {{ .component }}
{{- end }}

{{- define "static-server.labels" -}}
helm.sh/chart: {{ include "static-server.chart" .root }}
{{ include "static-server.selectorLabels" . }}
app.kubernetes.io/version: {{ .root.Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .root.Release.Service }}
{{- end }}

{{/* The names of the enabled components, separated by commas. */}}
{{- define "static-server.enabled" -}}
{{- $enabled := list }}
{{- range $name := list "landing" "docs" }}
{{- if (index $.Values $name).enabled }}{{ $enabled = append $enabled $name }}{{ end }}
{{- end }}
{{- join "," $enabled -}}
{{- end }}

{{/* The image reference. A digest wins over a tag. The tag defaults to appVersion. Argument: dict "root" . "values" <component values> */}}
{{- define "static-server.image" -}}
{{- if .values.imageDigest -}}
{{- printf "%s@%s" .values.imageRepository .values.imageDigest -}}
{{- else -}}
{{- printf "%s:%s" .values.imageRepository (default .root.Chart.AppVersion .values.imageTag) -}}
{{- end -}}
{{- end }}

{{/* The public address of a component: the value, or built from host, path and TLS secret, or empty. */}}
{{- define "static-server.publicUrl" -}}
{{- if .publicUrl -}}
{{- trimSuffix "/" .publicUrl -}}
{{- else if .ingressHost -}}
{{- printf "%s://%s%s" (ternary "https" "http" (ne (default "" .ingressTlsSecret) "")) .ingressHost (trimSuffix "/" (default "" .ingressPath)) -}}
{{- end -}}
{{- end }}

{{/* The path of a routing rule: the path, or / at the root of a host. */}}
{{- define "static-server.rulePath" -}}
{{- if . -}}{{ . }}{{- else -}}/{{- end -}}
{{- end }}

{{/* The address of the documentation for the landing page: the value, or the enabled docs component, or empty. */}}
{{- define "static-server.docsUrl" -}}
{{- if not .Values.landing.showDocsLink -}}
{{- else if .Values.landing.docsUrl -}}
{{- trimSuffix "/" .Values.landing.docsUrl -}}
{{- else if .Values.docs.enabled -}}
{{- include "static-server.publicUrl" .Values.docs -}}
{{- end -}}
{{- end }}

{{/*
The security context of the pod. With hardeningEnabled it is fixed and a value cannot weaken it (the
schema rejects one). Without it the chart sets none and the operator's podSecurityContext applies.
Argument: the values of the component.
*/}}
{{- define "static-server.podSecurityContext" -}}
{{- if .hardeningEnabled -}}
runAsNonRoot: true
runAsUser: 65532
runAsGroup: 65532
fsGroup: 65532
seccompProfile:
  type: RuntimeDefault
{{- else -}}
{{- with .podSecurityContext }}{{ toYaml . }}{{ end -}}
{{- end -}}
{{- end }}

{{/* The security context of the container, by the same rule. Argument: the values of the component. */}}
{{- define "static-server.securityContext" -}}
{{- if .hardeningEnabled -}}
{{ include "static-server.hardenedContainerContext" . }}
{{- else -}}
{{- with .securityContext }}{{ toYaml . }}{{ end -}}
{{- end -}}
{{- end }}

{{- define "static-server.hardenedContainerContext" -}}
privileged: false
allowPrivilegeEscalation: false
readOnlyRootFilesystem: true
runAsNonRoot: true
runAsUser: 65532
runAsGroup: 65532
capabilities:
  drop: ["ALL"]
seccompProfile:
  type: RuntimeDefault
{{- end }}

{{/* The variables the chart sets itself. extraEnv may not name one of them. */}}
{{- define "static-server.ownedEnv" -}}
STATIC_SERVER_LISTEN_ADDR STATIC_SERVER_PUBLIC_URL STATIC_SERVER_VAR_IMPRINT_URL STATIC_SERVER_VAR_PRIVACY_URL STATIC_SERVER_VAR_DOCS_URL STATIC_SERVER_VAR_REPOSITORY_URL STATIC_SERVER_METRICS_LISTEN_ADDR STATIC_SERVER_TLS_CERT_FILE STATIC_SERVER_TLS_KEY_FILE STATIC_SERVER_BEHIND_TLS_PROXY STATIC_SERVER_LOG_LEVEL STATIC_SERVER_DIR STATIC_SERVER_MANIFEST STATIC_SERVER_MODE
{{- end }}

{{/* Fails when extraEnv names a variable that the chart owns, any other setting of the server
(STATIC_SERVER_ without VAR_) or GODEBUG. A value of a manifest variable (STATIC_SERVER_VAR_*) is
allowed unless the chart sets it. Argument: the list. */}}
{{- define "static-server.checkExtraEnv" -}}
{{- $owned := splitList " " (include "static-server.ownedEnv" .) }}
{{- range . }}
{{- if or (has .name $owned) (and (hasPrefix "STATIC_SERVER_" .name) (not (hasPrefix "STATIC_SERVER_VAR_" .name))) (eq .name "GODEBUG") }}
{{- fail (printf "extraEnv: %s is set by the chart or changes the server. Use the values of the chart instead" .name) }}
{{- end }}
{{- end }}
{{- end }}
