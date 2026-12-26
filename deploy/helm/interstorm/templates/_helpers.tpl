{{/*
Standard name/label helpers — same shape `helm create`'s own scaffold
generates, kept unmodified so this chart behaves the way anyone already
familiar with Helm conventions expects.
*/}}

{{- define "interstorm.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "interstorm.fullname" -}}
{{- if .Values.fullnameOverride -}}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- $name := default .Chart.Name .Values.nameOverride -}}
{{- if contains $name .Release.Name -}}
{{- .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{- define "interstorm.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "interstorm.labels" -}}
helm.sh/chart: {{ include "interstorm.chart" . }}
app.kubernetes.io/name: {{ include "interstorm.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- if .Chart.AppVersion }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
{{- end }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end -}}

{{/* Component-scoped labels/selector take a (root-context, component-name) pair via dict, e.g. (dict "root" . "component" "api") — every Deployment/Service/etc. below calls these the same way so a component's own Pods are never accidentally selected by a sibling's Service. */}}
{{- define "interstorm.selectorLabels" -}}
app.kubernetes.io/name: {{ include "interstorm.name" .root }}
app.kubernetes.io/instance: {{ .root.Release.Name }}
app.kubernetes.io/component: {{ .component }}
{{- end -}}

{{- define "interstorm.componentLabels" -}}
{{ include "interstorm.labels" .root }}
app.kubernetes.io/component: {{ .component }}
{{- end -}}

{{- define "interstorm.componentFullname" -}}
{{- printf "%s-%s" (include "interstorm.fullname" .root) .component | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{/*
Secret name every component's env reads from — either the chart's own
generated Secret, or Values.secrets.existingSecret when the caller manages
one themselves (see values.yaml's own doc comment on that field).
*/}}
{{- define "interstorm.secretName" -}}
{{- if .Values.secrets.existingSecret -}}
{{- .Values.secrets.existingSecret -}}
{{- else -}}
{{- include "interstorm.fullname" . -}}-secret
{{- end -}}
{{- end -}}

{{/*
Derived connection strings/URLs — computed once here so every template
that needs one (Secret, Deployments, NOTES.txt) agrees, instead of each
hand-rolling its own copy that could drift.
*/}}

{{- define "interstorm.databaseUrl" -}}
{{- if not .Values.postgres.enabled -}}
{{- required "externalDatabaseUrl is required when postgres.enabled is false" .Values.externalDatabaseUrl -}}
{{- else -}}
{{- printf "postgres://%s:%s@%s-postgres:5432/%s?sslmode=disable" .Values.postgres.username (required "secrets.postgresPassword is required" .Values.secrets.postgresPassword) (include "interstorm.fullname" .) .Values.postgres.database -}}
{{- end -}}
{{- end -}}

{{- define "interstorm.redisUrl" -}}
{{- if not .Values.valkey.enabled -}}
{{- required "externalRedisUrl is required when valkey.enabled is false" .Values.externalRedisUrl -}}
{{- else -}}
{{- printf "redis://:%s@%s-valkey:6379/0" (required "secrets.valkeyPassword is required when valkey.enabled" .Values.secrets.valkeyPassword | urlquery | replace "+" "%20") (include "interstorm.fullname" .) -}}
{{- end -}}
{{- end -}}

{{/*
Knowledge-base DSNs. Bundled (knowledgeBase.enabled) or external (the two
values), mirroring interstorm.databaseUrl/interstorm.redisUrl above — every template that
needs one (Secret, and through it the api Deployment) reads these instead of
hand-rolling a copy. urlquery keeps a password with @, /, : or # out of the
URL's own syntax; pgx percent-decodes it back before authenticating.
*/}}

{{- define "interstorm.knowledgeBaseAppDsn" -}}
{{- if .Values.knowledgeBase.enabled -}}
{{- printf "postgres://kb_app:%s@%s-kb:5432/%s?sslmode=disable" (required "secrets.kbAppPassword is required when knowledgeBase.enabled" .Values.secrets.kbAppPassword | urlquery | replace "+" "%20") (include "interstorm.fullname" .) .Values.knowledgeBase.database -}}
{{- else -}}
{{- .Values.knowledgeBase.appDsn -}}
{{- end -}}
{{- end -}}

{{- define "interstorm.knowledgeBaseReaderDsn" -}}
{{- if .Values.knowledgeBase.enabled -}}
{{- printf "postgres://kb_reader:%s@%s-kb:5432/%s?sslmode=disable" (required "secrets.kbReaderPassword is required when knowledgeBase.enabled" .Values.secrets.kbReaderPassword | urlquery | replace "+" "%20") (include "interstorm.fullname" .) .Values.knowledgeBase.database -}}
{{- else -}}
{{- .Values.knowledgeBase.readerDsn -}}
{{- end -}}
{{- end -}}

{{/*
The bundled rustfs dependency's own "rustfs.fullname" helper, replicated
here verbatim (see
https://github.com/rustfs/rustfs/blob/main/helm/rustfs/templates/_helpers.tpl).
This isn't a guess: Helm never templates values.yaml, so a subchart's own
computed resource names can't be threaded back up through values — the only
way a parent chart's templates can address a dependency's resources by name
is to recompute the same name from the same inputs (.Release.Name and the
dependency's own override values, both equally visible here and in the
subchart). Keep this in sync if that upstream helper ever changes shape —
`helm template` catches drift immediately since the predicted Service/Secret
name would stop matching what the subchart actually renders.
*/}}
{{- define "interstorm.rustfsFullname" -}}
{{- if .Values.rustfs.fullnameOverride -}}
{{- .Values.rustfs.fullnameOverride | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- $name := default "rustfs" .Values.rustfs.nameOverride -}}
{{- if contains $name .Release.Name -}}
{{- .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{/*
In-cluster address of the bundled rustfs dependency's own Service (named
"<rustfs.fullname>-svc" by that chart's templates/service.yaml, unconditionally
— i.e. regardless of mode.standalone vs mode.distributed).
*/}}
{{- define "interstorm.rustfsEndpoint" -}}
{{- printf "%s-svc:%v" (include "interstorm.rustfsFullname" .) (.Values.rustfs.service.endpoint.port | default 9000) -}}
{{- end -}}

{{/*
Secret holding the bundled rustfs dependency's own access/secret key —
either that chart's own generated Secret (mirroring its "rustfs.secretName"
helper the same way interstorm.rustfsFullname mirrors "rustfs.fullname" above), or
rustfs.secret.existingSecret verbatim when the operator brought their own.
Either way the keys are RUSTFS_ACCESS_KEY/RUSTFS_SECRET_KEY — that chart's
own envFrom expects those exact names, so api/deployment.yaml reads the same
two keys from here instead of interstorm's own Secret, keeping the bundled
instance's credentials at a single source of truth
(rustfs.secret.rustfs.access_key/secret_key) instead of asking the operator
to enter the same value twice.
*/}}
{{- define "interstorm.rustfsSecretName" -}}
{{- if .Values.rustfs.secret.existingSecret -}}
{{- .Values.rustfs.secret.existingSecret -}}
{{- else -}}
{{- printf "%s-secret" (include "interstorm.rustfsFullname" .) -}}
{{- end -}}
{{- end -}}

{{- define "interstorm.storageEndpoint" -}}
{{- if .Values.storage.endpoint -}}
{{- .Values.storage.endpoint -}}
{{- else if .Values.rustfs.enabled -}}
{{- include "interstorm.rustfsEndpoint" . -}}
{{- else -}}
{{- required "storage.endpoint is required when rustfs.enabled is false (e.g. s3.amazonaws.com, or a region-specific S3 endpoint)" .Values.storage.endpoint -}}
{{- end -}}
{{- end -}}

{{- define "interstorm.storagePublicUrl" -}}
{{- if .Values.storage.publicUrl -}}
{{- .Values.storage.publicUrl -}}
{{- else if .Values.publicUrl -}}
{{- printf "%s/storage" .Values.publicUrl -}}
{{- else -}}
{{- print "http://localhost/storage" -}}
{{- end -}}
{{- end -}}

{{/*
Namespace the kubernetes sandbox backend creates Jobs/Pods/environment
Deployments in — and the same namespace templates/agent-runner/role.yaml +
rolebinding.yaml grant RBAC in, so the two never drift apart (see
agentRunner.sandbox.namespace's own doc comment in values.yaml on why that
matters).

Empty (the default) resolves to "<release-name>-sandbox", a namespace
templates/agent-runner/sandbox-namespace.yaml creates — dedicated to
sandboxes/environments only, never the release's own namespace alongside
postgres/valkey/rustfs/api/web/gateway. This matters more than it would for
a typical scoped Role: the RBAC this chart grants here includes
patch/delete on Deployments and Services (needed for environment
start/stop/port-forward management), which Kubernetes RBAC cannot scope to
"only objects this ServiceAccount created" — granting it in the release's
own namespace would let agent-runner's ServiceAccount patch or delete this
chart's own api/gateway/web Deployments/Services, not just sandbox ones.
*/}}
{{- define "interstorm.sandboxNamespace" -}}
{{- default (printf "%s-sandbox" .Release.Name) .Values.agentRunner.sandbox.namespace -}}
{{- end -}}

{{/*
SITE_ADDRESS for the gateway's Caddyfile (see that file's own doc comment
on what this controls). When an Ingress fronts the gateway, TLS is
terminated there, so Caddy itself should stay plain HTTP — provisioning
its own certificate for the same hostname would be redundant at best and,
since Caddy's automatic HTTPS needs ports 80+443 reachable directly from
the internet (not true once an Ingress/LoadBalancer sits in front), would
simply fail at worst. Falls back to publicUrl's own host when set and no
Ingress is used (a LoadBalancer Service exposing the gateway directly), or
plain ":80" when neither is configured. gateway.autoHttps: false forces
plain HTTP even without an Ingress, for TLS terminated by another external
proxy (Istio VirtualService, Gateway API route, tunnel); it is redundant
(already plain HTTP) when ingress.enabled is true. Only a real boolean false
counts, so a null/unset value keeps automatic HTTPS.
*/}}
{{- define "interstorm.gatewaySiteAddress" -}}
{{- if or .Values.ingress.enabled (and (kindIs "bool" .Values.gateway.autoHttps) (not .Values.gateway.autoHttps)) -}}
:80
{{- else if .Values.publicUrl -}}
{{- (urlParse .Values.publicUrl).host -}}
{{- else -}}
:80
{{- end -}}
{{- end -}}

{{/* Meeting coordination uses the same Valkey instance as LiveKit and Interstorm PRO. */}}
{{- define "interstorm.meetingsRedisAddress" -}}
{{- if .Values.meetings.redisAddress -}}
{{- .Values.meetings.redisAddress -}}
{{- else if .Values.valkey.enabled -}}
{{- printf "%s-valkey:6379" (include "interstorm.fullname" .) -}}
{{- else -}}
{{- required "meetings.redisAddress is required when valkey.enabled is false" .Values.meetings.redisAddress -}}
{{- end -}}
{{- end -}}

{{- define "interstorm.meetingsRedisPassword" -}}
{{- if .Values.secrets.meetingRedisPassword -}}
{{- .Values.secrets.meetingRedisPassword -}}
{{- else if .Values.valkey.enabled -}}
{{- required "secrets.valkeyPassword is required when valkey.enabled" .Values.secrets.valkeyPassword -}}
{{- else -}}
{{- required "secrets.meetingRedisPassword is required for external Redis" .Values.secrets.meetingRedisPassword -}}
{{- end -}}
{{- end -}}

{{/* LiveKit's non-secret config is shared by Compose-style ConfigMap mounts and
TURN-enabled Secret mounts. TURN credentials are included only when the caller
explicitly renders a Secret, never in the ConfigMap. */}}
{{- define "interstorm.livekitConfig" -}}
port: 7880
bind_addresses:
  - 0.0.0.0
rtc:
  tcp_port: 7881
  port_range_start: 50000
  port_range_end: 60000
  use_external_ip: true
{{- if .includeTurn }}
  turn_servers:
    - host: {{ required "meetings.livekit.turn.host is required when TURN is enabled" .root.Values.meetings.livekit.turn.host | quote }}
      port: {{ .root.Values.meetings.livekit.turn.port }}
      protocol: {{ .root.Values.meetings.livekit.turn.protocol | quote }}
      username: {{ required "secrets.meetingTurnUsername is required when TURN is enabled" .root.Values.secrets.meetingTurnUsername | quote }}
      credential: {{ required "secrets.meetingTurnCredential is required when TURN is enabled" .root.Values.secrets.meetingTurnCredential | quote }}
{{- end }}
webhook:
  api_key: {{ if .webhookAPIKey }}{{ .webhookAPIKey | quote }}{{ else }}__LIVEKIT_API_KEY__{{ end }}
  urls:
    - http://{{ include "interstorm.fullname" .root }}-api:8080/api/v1/webhooks/livekit
logging:
  level: info
{{- end -}}

{{- define "interstorm.meetingsPublicUrl" -}}
{{- if .Values.meetings.publicUrl -}}
{{- .Values.meetings.publicUrl -}}
{{- else if .Values.publicUrl -}}
{{- $parsed := urlParse .Values.publicUrl -}}
{{- $scheme := "ws" -}}
{{- if eq $parsed.scheme "https" -}}{{- $scheme = "wss" -}}{{- end -}}
{{- printf "%s://%s/livekit" $scheme $parsed.host -}}
{{- else -}}
{{- required "meetings.publicUrl or publicUrl is required when meetings are enabled" .Values.meetings.publicUrl -}}
{{- end -}}
{{- end -}}

{{/*
The plugins volume shared between api (writer) and gateway (reader) — see
values.yaml's api.plugins.persistence doc comment. One definition so the
api and gateway Deployments can never reference the volume differently.
*/}}
{{- define "interstorm.pluginsVolume" -}}
{{- if .Values.api.plugins.persistence.enabled -}}
persistentVolumeClaim:
  claimName: {{ include "interstorm.fullname" . }}-plugins
{{- else -}}
emptyDir: {}
{{- end -}}
{{- end -}}

{{/*
The address a browser is told to reach a forwarded environment port on
(GET /environments/config echoes it, and the plain-HTTP site preview builds
"http://<this>:<host port>" from it). Explicit value first, otherwise
publicUrl's host with its port dropped: every consumer appends a port of its
own, so keeping the NodePort in here would hand out an address no browser can
open. Note this only ever names a manual port forward; the studio's site
preview is proxied through the gateway and needs no host or port of its own.
*/}}
{{- define "interstorm.portForwardHost" -}}
{{- if .Values.environments.portForwardHost -}}
{{- .Values.environments.portForwardHost -}}
{{- else if .Values.publicUrl -}}
{{- first (splitList ":" (urlParse .Values.publicUrl).host) -}}
{{- end -}}
{{- end -}}

{{/*
The domain site subdomains ({slug}.<base>) and preview hosts
(pv-<id>.<base>) are minted under. services/api derives the same value from
PUBLIC_URL when this is empty (config.baseDomainFromPublicURL), so the fallback
here only makes the rendered manifest say what will actually happen. A bare IP
or a single-label host stays empty, matching that function's own rule: neither
can carry subdomains, so both features stay off instead of publishing addresses
that will not resolve.
*/}}
{{- define "interstorm.sitesBaseDomain" -}}
{{- if .Values.sites.baseDomain -}}
{{- .Values.sites.baseDomain -}}
{{- else if .Values.publicUrl -}}
{{- $host := (urlParse .Values.publicUrl).host -}}
{{- $host = first (splitList ":" $host) -}}
{{- $bare := "^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$" -}}
{{- $ipv4 := "^[0-9]+(\\.[0-9]+)+$" -}}
{{- if and (regexMatch $bare (lower $host)) (not (regexMatch $ipv4 (lower $host))) -}}
{{- lower $host -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{/*
The sites_hosting volume shared by api (writer) and gateway (reader) — see
values.yaml's sitesHosting doc comment. One definition so the two Pods can
never reference a different volume, which is the whole point of the feature:
a published site the gateway cannot read is a 404 the operator cannot explain.
existingClaim wins (the operator brought the volume); then the chart's own PVC;
otherwise nothing is mounted at all, which is what sitesHosting.enabled: false
means.
*/}}
{{- define "interstorm.sitesHostingClaimName" -}}
{{- if .Values.sitesHosting.existingClaim -}}
{{- .Values.sitesHosting.existingClaim -}}
{{- else if .Values.sitesHosting.persistence.enabled -}}
{{- include "interstorm.fullname" . }}-sites
{{- end -}}
{{- end -}}

{{- define "interstorm.sitesHostingVolume" -}}
{{- $claim := include "interstorm.sitesHostingClaimName" . -}}
{{- if $claim -}}
persistentVolumeClaim:
  claimName: {{ $claim }}
{{- else -}}
emptyDir: {}
{{- end -}}
{{- end -}}

{{/*
Where sites_hosting is mounted in both Pods. The api side passes the same value
as INTERSTORM_SITES_HOSTING_DIR: an empty one is what turns site publishing off
in the service (site.interstormHostingConfigured), so a disabled mount must not
leave a default directory behind — otherwise publishing would report itself
configured, write into the Pod's own filesystem and serve nothing.
*/}}
{{- define "interstorm.sitesHostingMountPath" -}}
{{- if .Values.sitesHosting.enabled -}}
{{- .Values.sitesHosting.mountPath | default "/var/www/sites" -}}
{{- end -}}
{{- end -}}
