{{/* SPDX-License-Identifier: Apache-2.0 */}}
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

{{/* The name of a component resource, at most 63 characters. Only the base is cut, so two components never get one name. Argument: dict "root" . "component" "landing" */}}
{{- define "static-server.componentName" -}}
{{- $room := sub 62 (len .component) | int }}
{{- printf "%s-%s" (include "static-server.fullname" .root | trunc $room | trimSuffix "-") .component }}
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
STATIC_SERVER_LISTEN_ADDR STATIC_SERVER_LANGUAGE_STARTS STATIC_SERVER_DEFAULT_LANGUAGE STATIC_SERVER_PUBLIC_URL STATIC_SERVER_VAR_IMPRINT_URL STATIC_SERVER_VAR_PRIVACY_URL STATIC_SERVER_VAR_PRIVACY_SELF_HOSTING STATIC_SERVER_VAR_PRIVACY_HETZNER_HOSTING STATIC_SERVER_VAR_PRIVACY_CLOUDFLARE STATIC_SERVER_VAR_PRIVACY_HETZNER_MAIL STATIC_SERVER_VAR_DOCS_URL STATIC_SERVER_VAR_REPOSITORY_URL STATIC_SERVER_METRICS_LISTEN_ADDR STATIC_SERVER_TLS_CERT_FILE STATIC_SERVER_TLS_KEY_FILE STATIC_SERVER_BEHIND_TLS_PROXY STATIC_SERVER_LOG_LEVEL STATIC_SERVER_DIR STATIC_SERVER_MANIFEST STATIC_SERVER_MODE
{{- end }}

{{/* Fails when extraEnv names a variable that the chart owns, any other setting of the server
(STATIC_SERVER_ without VAR_) or GODEBUG. A value of a manifest variable (STATIC_SERVER_VAR_*) is
allowed unless the chart sets it. The chart owns every STATIC_SERVER_VAR_OPERATOR_ name. Argument: the list. */}}
{{- define "static-server.checkExtraEnv" -}}
{{- $owned := splitList " " (include "static-server.ownedEnv" .) }}
{{- range . }}
{{- if or (has .name $owned) (and (hasPrefix "STATIC_SERVER_" .name) (not (hasPrefix "STATIC_SERVER_VAR_" .name))) (hasPrefix "STATIC_SERVER_VAR_OPERATOR_" .name) (eq .name "GODEBUG") }}
{{- fail (printf "extraEnv: %s is set by the chart or changes the server. Use the values of the chart instead" .name) }}
{{- end }}
{{- end }}
{{- end }}

{{/* The environment of the server container of a component, as the items of an env list.
Argument: dict "root" . "component" "landing" "values" <component values> */}}
{{- define "static-server.containerEnv" -}}
{{- $values := .values }}
- name: STATIC_SERVER_LISTEN_ADDR
  value: ":3000"
{{- with include "static-server.publicUrl" $values }}
- name: STATIC_SERVER_PUBLIC_URL
  value: {{ . | quote }}
{{- end }}
{{- if ne (empty $values.languageStarts) (empty $values.defaultLanguage) }}
{{- fail "set languageStarts and defaultLanguage together" }}
{{- end }}
{{- if $values.languageStarts }}
{{- $pairs := list }}
{{- $found := false }}
{{- range $tag, $path := $values.languageStarts }}
{{- if or (empty $tag) (empty $path) (regexMatch "[,=]" (cat $tag $path)) }}
{{- fail "languageStarts requires nonempty tags and paths without commas or equals signs" }}
{{- end }}
{{- if eq (lower $tag) (lower $values.defaultLanguage) }}
{{- $found = true }}
{{- end }}
{{- $pairs = append $pairs (printf "%s=%s" $tag $path) }}
{{- end }}
{{- if not $found }}
{{- fail "defaultLanguage must name a key in languageStarts" }}
{{- end }}
- name: STATIC_SERVER_LANGUAGE_STARTS
  value: {{ join "," $pairs | quote }}
- name: STATIC_SERVER_DEFAULT_LANGUAGE
  value: {{ $values.defaultLanguage | quote }}
{{- end }}
{{- /* The variables are always set, also to an empty value: an empty value removes the link that the image has by default. */}}
- name: STATIC_SERVER_VAR_IMPRINT_URL
  value: {{ .root.Values.imprintUrl | quote }}
- name: STATIC_SERVER_VAR_PRIVACY_URL
  value: {{ .root.Values.privacyUrl | quote }}
{{- if eq .component "landing" }}
- name: STATIC_SERVER_VAR_DOCS_URL
  value: {{ include "static-server.docsUrl" .root | quote }}
- name: STATIC_SERVER_VAR_REPOSITORY_URL
  value: {{ $values.repositoryUrl | quote }}
{{- /* The imprint and the privacy page of the landing page. A block is on for any value that is not
empty, also "false", so a setting that is off is the empty value. */}}
- name: STATIC_SERVER_VAR_PRIVACY_SELF_HOSTING
  value: "{{ if .root.Values.privacySelfHosting }}true{{ end }}"
- name: STATIC_SERVER_VAR_PRIVACY_HETZNER_HOSTING
  value: "{{ if .root.Values.privacyHetznerHosting }}true{{ end }}"
- name: STATIC_SERVER_VAR_PRIVACY_CLOUDFLARE
  value: "{{ if .root.Values.privacyCloudflare }}true{{ end }}"
- name: STATIC_SERVER_VAR_PRIVACY_HETZNER_MAIL
  value: "{{ if .root.Values.privacyHetznerMail }}true{{ end }}"
- name: STATIC_SERVER_VAR_OPERATOR_NAME
  value: {{ .root.Values.operator.name | quote }}
- name: STATIC_SERVER_VAR_OPERATOR_STREET
  value: {{ .root.Values.operator.street | quote }}
- name: STATIC_SERVER_VAR_OPERATOR_POSTAL_CODE
  value: {{ .root.Values.operator.postalCode | quote }}
- name: STATIC_SERVER_VAR_OPERATOR_CITY
  value: {{ .root.Values.operator.city | quote }}
- name: STATIC_SERVER_VAR_OPERATOR_EMAIL
  value: {{ .root.Values.operator.email | quote }}
- name: STATIC_SERVER_VAR_OPERATOR_COUNTRY
  value: {{ .root.Values.operator.country | quote }}
- name: STATIC_SERVER_VAR_OPERATOR_PHONE
  value: {{ .root.Values.operator.phone | quote }}
- name: STATIC_SERVER_VAR_OPERATOR_REPRESENTATIVE
  value: {{ .root.Values.operator.representative | quote }}
- name: STATIC_SERVER_VAR_OPERATOR_REGISTER
  value: {{ .root.Values.operator.register | quote }}
- name: STATIC_SERVER_VAR_OPERATOR_VAT_ID
  value: {{ .root.Values.operator.vatId | quote }}
- name: STATIC_SERVER_VAR_OPERATOR_CONTENT_RESPONSIBLE
  value: {{ .root.Values.operator.contentResponsible | quote }}
- name: STATIC_SERVER_VAR_OPERATOR_DATA_PROTECTION
  value: {{ .root.Values.operator.dataProtection | quote }}
{{- end }}
{{- if $values.metricsEnabled }}
- name: STATIC_SERVER_METRICS_LISTEN_ADDR
  value: "0.0.0.0:9091"
{{- end }}
{{- if $values.tlsSecretName }}
- name: STATIC_SERVER_TLS_CERT_FILE
  value: /tls/tls.crt
- name: STATIC_SERVER_TLS_KEY_FILE
  value: /tls/tls.key
{{- end }}
- name: STATIC_SERVER_BEHIND_TLS_PROXY
  value: {{ $values.behindTlsProxy | quote }}
- name: STATIC_SERVER_LOG_LEVEL
  value: {{ $values.logLevel | quote }}
{{- with $values.extraEnv }}
{{- include "static-server.checkExtraEnv" . }}
{{ toYaml . }}
{{- end }}
{{- end }}

{{/* The image of the test pod: repository, tag and digest. */}}
{{- define "static-server.testImage" -}}
{{- if .digest -}}
{{- printf "%s:%s@%s" .repository .tag .digest -}}
{{- else -}}
{{- printf "%s:%s" .repository .tag -}}
{{- end -}}
{{- end }}

{{/* The base path of a component: the path of its public address, without a trailing slash, or empty. */}}
{{- define "static-server.basePath" -}}
{{- $url := include "static-server.publicUrl" . -}}
{{- if $url -}}
{{- $parts := regexSplit "^https?://[^/]+" $url 2 -}}
{{- trimSuffix "/" (last $parts) -}}
{{- end -}}
{{- end }}
