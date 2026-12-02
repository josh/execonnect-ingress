{{- define "execonnect-ingress.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" }}
{{- end }}

{{- define "execonnect-ingress.fullname" -}}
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

{{- define "execonnect-ingress.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{- end }}

{{- define "execonnect-ingress.labels" -}}
helm.sh/chart: {{ include "execonnect-ingress.chart" . }}
{{ include "execonnect-ingress.selectorLabels" . }}
{{- if .Chart.AppVersion }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
{{- end }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end }}

{{- define "execonnect-ingress.selectorLabels" -}}
app.kubernetes.io/name: {{ include "execonnect-ingress.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end }}

{{- define "execonnect-ingress.serviceAccountName" -}}
{{- if .Values.serviceAccount.create }}
{{- default (include "execonnect-ingress.fullname" .) .Values.serviceAccount.name }}
{{- else }}
{{- default "default" .Values.serviceAccount.name }}
{{- end }}
{{- end }}

{{- define "execonnect-ingress.claimName" -}}
{{- default (include "execonnect-ingress.fullname" .) .Values.persistence.existingClaim }}
{{- end }}

{{- define "execonnect-ingress.cidr" -}}
{{- $host := . | toString | trimPrefix "[" | trimSuffix "]" -}}
{{- if contains "/" $host -}}
{{- $host -}}
{{- else if contains ":" $host -}}
{{- printf "%s/128" $host -}}
{{- else -}}
{{- printf "%s/32" $host -}}
{{- end -}}
{{- end -}}

{{- define "execonnect-ingress.imageTag" -}}
{{- if .Values.image.tag -}}
    {{- .Values.image.tag -}}
{{- else -}}
    {{ .Chart.AppVersion }}
{{- end -}}
{{- end -}}
