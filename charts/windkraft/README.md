# windkraft

The Windkraft API server and web app. PostgreSQL is not part of the chart.

**Homepage:** <https://github.com/ostendorf-cloud/windkraft>

How to install it: [Install with Helm](https://github.com/ostendorf-cloud/windkraft/blob/main/docs/02.guides/2.install-with-helm.md).

## Hosts and paths

Every component has `ingressHost` and `ingressPath`. The chart derives the public address of each component from them (`https://` plus host plus path) and gives it to the image as `STATIC_SERVER_PUBLIC_URL`. Both layouts work with the same images:

| Layout | Values |
|---|---|
| One host per component | `ingressHost` of each component, no `ingressPath`. |
| One host with paths | The same `ingressHost` everywhere. `app.ingressPath: /app`, `docs.ingressPath: /docs`, `api.ingressPath: /api`. The landing page has no path: its `robots.txt` counts only at the root of a host. |

The chart creates an Ingress with `ingressEnabled` and a Gateway API HTTPRoute with `httpRouteEnabled`. Both are off by default.

The app, the documentation and the landing page serve themselves below their path, so their routes keep the path. The server answers only `/v1`, so the route of the API removes its prefix:

- The HTTPRoute of the chart has a `URLRewrite` filter with `ReplacePrefixMatch: /`.
- An Ingress needs the rewrite of its controller, set in `api.ingressAnnotations`. The chart does not hide the differences. For ingress-nginx set `api.ingressRulePath: /api(/|$)(.*)` and the annotations `nginx.ingress.kubernetes.io/use-regex: "true"` and `nginx.ingress.kubernetes.io/rewrite-target: /$2`. For Traefik create a `StripPrefix` middleware and name it in `traefik.ingress.kubernetes.io/router.middlewares`.

The sign-in cookie belongs to the API and has the path `/`, so the app and the API work on one host. The app tells the API its path as `WINDKRAFT_WEB_PATH`, so the redirects after the sign-in land in the app.

## Source Code

* <https://github.com/ostendorf-cloud/windkraft>

## Requirements

Kubernetes: `>=1.30.0-0`

## Values

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| additionalAnnotations | object | `{}` | String annotations for every resource and pod template. Resource and chart annotations take precedence. |
| additionalLabels | object | `{}` | String labels for every resource and pod template. Scoped labels override these, and chart labels take precedence. |
| api.affinity | object | `{}` | Affinity of the API pods. |
| api.allowedGithubIds | list | `[]` | Numeric GitHub IDs that may sign in (`WINDKRAFT_ALLOWED_GITHUB_IDS`), as strings. |
| api.allowedHosts | list | `[]` | Host names the API answers to (`WINDKRAFT_ALLOWED_HOSTS`). Empty means `ingressHost`. |
| api.allowedLogins | list | `[]` | GitHub logins that may sign in (`WINDKRAFT_ALLOWED_LOGINS`). At least one of the two lists is needed. |
| api.allowedOrigins | list | `[]` | Origins of the web app (`WINDKRAFT_ALLOWED_ORIGINS`). Empty means `https://` plus `app.ingressHost`. |
| api.clientIpHeader | string | `""` | Header a trusted proxy sets to the client address, for example `CF-Connecting-IP` (`WINDKRAFT_CLIENT_IP_HEADER`). Empty uses the address of the connection. |
| api.databaseUrlSecretKey | string | `"url"` | Key in that Secret. |
| api.databaseUrlSecretName | string | `""` | Name of the existing Secret that holds the PostgreSQL connection string (`WINDKRAFT_DATABASE_URL`). |
| api.extraEnv | list | `[]` | More environment variables for the API and the migration Job, in the form of a container `env` list. An entry may use `valueFrom`. It also takes the standard variables of OpenTelemetry: `OTEL_EXPORTER_OTLP_ENDPOINT`, for example `http://otel-collector:4318`, sends the metrics over OTLP. |
| api.extraVolumeMounts | list | `[]` | More volume mounts for the API and the migration Job. Only the API mounts the built-in recordings volume `data`. |
| api.extraVolumes | list | `[]` | More volumes for the API and the migration Job, for example a Secret that holds a file for a `_FILE` setting. |
| api.githubApiUrl | string | `""` | Base URL of the GitHub API, for GitHub Enterprise Server (`WINDKRAFT_GITHUB_API_URL`). Empty means `https://api.github.com`. |
| api.githubAppId | string | `""` | ID of the GitHub App that reads issues (`WINDKRAFT_GITHUB_APP_ID`). It is not the OAuth App of the sign-in. Empty switches GitHub issues off. Set `githubAppSecretName` with it. |
| api.githubAppPrivateKeyKey | string | `"private-key"` | Key in that Secret for the PEM private key (`WINDKRAFT_GITHUB_APP_PRIVATE_KEY`). |
| api.githubAppSecretName | string | `""` | Name of the existing Secret that holds the private key of the GitHub App and the secret of its webhook. |
| api.githubAppWebhookSecretKey | string | `"webhook-secret"` | Key in that Secret for the webhook secret (`WINDKRAFT_GITHUB_WEBHOOK_SECRET`). |
| api.githubChecksAppId | string | `""` | ID of the GitHub App with which the server reads the checks of the default branches (`WINDKRAFT_GITHUB_CHECKS_APP_ID`), for example `"123456"`. It may only read, and it is not the App of `githubAppId`. Empty turns the hold on a red default branch off. |
| api.githubChecksAppPrivateKeyKey | string | `"private-key"` | Key of the private key (PEM) in that Secret. |
| api.githubChecksAppSecretName | string | `""` | Name of the existing Secret that holds the private key of the GitHub App, and its webhook secret. Required with `githubChecksAppId`. The chart never takes the values. |
| api.githubChecksAppWebhookSecretKey | string | `""` | Key of the webhook secret in that Secret, for example `webhook-secret`. Empty sets no webhook secret: the server then takes no webhook and looks every minute. |
| api.githubClientId | string | `""` | Client ID of the GitHub OAuth App (`WINDKRAFT_GITHUB_CLIENT_ID`). |
| api.githubClientSecretKey | string | `"client-secret"` | Key in that Secret. |
| api.githubClientSecretName | string | `""` | Name of the existing Secret that holds the client secret of the GitHub OAuth App. |
| api.hardeningEnabled | bool | `true` | Harden the API pod and container: non-root user 65532, read-only root file system, no privilege escalation, all capabilities dropped, seccomp `RuntimeDefault`. With `false` the chart sets only `podSecurityContext` and `securityContext`. The migration Job and the test pod follow it. |
| api.hcloudTokenSecretKey | string | `"token"` | Key in that Secret. |
| api.hcloudTokenSecretName | string | `""` | Name of the existing Secret that holds an API token of the Hetzner Cloud project for rented servers, with read and write access (`WINDKRAFT_HCLOUD_TOKEN`). Use a project that holds nothing else. Empty turns rentals off. The chart never takes the value. |
| api.hostsSecretKey | string | `"master-key"` | Key in that Secret. |
| api.hostsSecretName | string | `""` | Name of the existing Secret that holds the master key of the hosts and of the stored GitHub login: 32 random bytes in base64 (`WINDKRAFT_HOSTS_SECRET`). Empty turns the hosts feature off. The chart never takes the value. |
| api.imageDigest | string | `""` | Digest of the API image, for example `sha256:...`. It replaces the tag. |
| api.imagePullPolicy | string | `"IfNotPresent"` | Pull policy of the API image. |
| api.imageRepository | string | `"ghcr.io/ostendorf-cloud/windkraft-api"` | Repository of the API image. |
| api.imageTag | string | `""` | Tag of the API image. Empty means the `appVersion` of the chart. |
| api.ingressAnnotations | object | `{}` | More annotations of the API Ingress, added to the ones of `ingressAnnotations` (for example the path rewrite of the controller). |
| api.ingressHost | string | `""` | Host of the API Ingress and HTTPRoute. Empty creates none. |
| api.ingressPath | string | `""` | Path prefix of the API on its host, for example `/api`. Empty means the root. The server always speaks `/v1`: the HTTPRoute removes the prefix with a `URLRewrite` filter, and an Ingress needs the rewrite annotation of its controller in `ingressAnnotations` (see the README). |
| api.ingressRulePath | string | `""` | The path of the API Ingress rule when it differs from the prefix. ingress-nginx removes a prefix with a regular expression, for example `/api(/|$)(.*)`. The rule then has the path type `ImplementationSpecific`. Empty uses `ingressPath` with the path type `Prefix`. |
| api.ingressTlsSecret | string | `""` | Name of the TLS Secret of the API host. Empty adds no TLS block. |
| api.instanceColor | string | `""` | Color of the label: `gray`, `blue`, `green`, `yellow`, `orange`, `red` or `purple` (`WINDKRAFT_INSTANCE_COLOR`). Empty means `gray`. It needs `instanceLabel`. |
| api.instanceLabel | string | `""` | Short label of this installation, for example `stage`, at most 20 characters (`WINDKRAFT_INSTANCE_LABEL`). The web app and `windkraft status` show it. Anyone who reaches the API can read it. Empty shows none. |
| api.linearApiKeyKey | string | `"api-key"` | Key in that Secret for the API key (`WINDKRAFT_LINEAR_API_KEY`). |
| api.linearSecretName | string | `""` | Name of the existing Secret that holds the Linear API key and the secret of the Linear webhook. Empty switches Linear issues off. |
| api.linearUsers | object | `{}` | The Linear email of each GitHub login (`WINDKRAFT_LINEAR_USERS`), for example `octocat: octocat@example.com`. A person without an entry can add no Linear source. Used only with `linearSecretName`. |
| api.linearWebhookSecretKey | string | `"webhook-secret"` | Key in that Secret for the webhook secret (`WINDKRAFT_LINEAR_WEBHOOK_SECRET`). |
| api.logLevel | string | `"info"` | Log level: `debug`, `info`, `warn` or `error` (`WINDKRAFT_LOG_LEVEL`). |
| api.migrationDeadlineSeconds | int | `240` |  |
| api.nodeSelector | object | `{}` | Node selector of the API pods. |
| api.persistenceAccessMode | string | `"ReadWriteOnce"` | Access mode of the claim the chart creates. |
| api.persistenceEnabled | bool | `true` | Keep the data of the server (recordings) on a PersistentVolumeClaim. The server always writes to `/data` (`WINDKRAFT_DATA_DIR`). With `false` an `emptyDir` is mounted there and the recordings are lost when the pod restarts. |
| api.persistenceExistingClaim | string | `""` | Name of an existing claim. Empty makes the chart create one. |
| api.persistenceSize | string | `"5Gi"` | Size of the claim the chart creates. |
| api.persistenceStorageClass | string | `""` | Storage class of the claim the chart creates. Empty uses the default class, `"-"` sets an empty class. |
| api.podAnnotations | object | `{}` | Annotations of the API pods. |
| api.podLabels | object | `{}` | Labels of the API pods. |
| api.podSecurityContext | object | `{}` | Security context of the API pod. Used only with `hardeningEnabled: false`. |
| api.publicUrl | string | `""` | Public base URL of the API (`WINDKRAFT_PUBLIC_API_URL`). It must use https. Empty means `https://` plus `ingressHost`. |
| api.resources | object | `{}` | Resources of the API container. Empty by default. Example: `{requests: {cpu: 100m, memory: 128Mi}, limits: {memory: 256Mi}}`. |
| api.securityContext | object | `{}` | Security context of the API container. Used only with `hardeningEnabled: false`. |
| api.serviceAccountAnnotations | object | `{}` | Annotations of the ServiceAccount. |
| api.serviceAccountCreate | bool | `true` | Create a ServiceAccount for the API. |
| api.serviceAccountName | string | `""` | Name of the ServiceAccount. Empty means the name of the component. |
| api.sessionIdleTimeout | string | `""` | Idle time after which a session ends (`WINDKRAFT_SESSION_IDLE_TIMEOUT`). Empty uses the default of the server. |
| api.sessionLifetime | string | `""` | Absolute lifetime of a session (`WINDKRAFT_SESSION_LIFETIME`). Empty uses the default of the server. |
| api.shutdownDrainSeconds | int | `5` | Seconds the server waits between failing `/readyz` and closing the listener (`WINDKRAFT_SHUTDOWN_DRAIN_DELAY`), 0 to 60. The pod gets this plus 45 seconds to stop. |
| api.tolerations | list | `[]` | Tolerations of the API pods. |
| app.affinity | object | `{}` | Affinity of the app pods. |
| app.apiUrl | string | `""` | Public origin of the API as the browser reaches it (`STATIC_SERVER_VAR_API_URL`). Empty means the public URL of the API. |
| app.behindTlsProxy | bool | `true` | Tell the server that a proxy ends TLS in front of it, so it sends `Strict-Transport-Security` (`STATIC_SERVER_BEHIND_TLS_PROXY`). |
| app.docsUrl | string | `""` | Address of the documentation site the app links to (`STATIC_SERVER_VAR_DOCS_URL`). Empty means the host of `docs` when `docs.enabled`, and else the documentation source on GitHub. |
| app.extraEnv | list | `[]` | More environment variables of the app server, in the form of a container `env` list. An entry may use `valueFrom`. |
| app.extraVolumeMounts | list | `[]` | More volume mounts of the app container. |
| app.extraVolumes | list | `[]` | More volumes of the app pod. |
| app.hardeningEnabled | bool | `true` | Harden the app pod and container: non-root user 65532, read-only root file system, no privilege escalation, all capabilities dropped, seccomp `RuntimeDefault`. With `false` the chart sets only `podSecurityContext` and `securityContext`. The test pod follows it. |
| app.imageDigest | string | `""` | Digest of the app image, for example `sha256:...`. It replaces the tag. |
| app.imagePullPolicy | string | `"IfNotPresent"` | Pull policy of the app image. |
| app.imageRepository | string | `"ghcr.io/ostendorf-cloud/windkraft-app"` | Repository of the app image. |
| app.imageTag | string | `""` | Tag of the app image. Empty means the `appVersion` of the chart. |
| app.ingressAnnotations | object | `{}` | More annotations of the app Ingress, added to the ones of `ingressAnnotations`. |
| app.ingressHost | string | `""` | Host of the app Ingress and HTTPRoute. Empty creates none. It must share the registrable domain of the API host. |
| app.ingressPath | string | `""` | Path prefix of the app on its host, for example `/app`. Empty means the root. The app serves itself below this path, so no rewrite is needed. |
| app.ingressTlsSecret | string | `""` | Name of the TLS Secret of the app host. Empty adds no TLS block. |
| app.logLevel | string | `"info"` | Log level: `debug`, `info`, `warn` or `error` (`STATIC_SERVER_LOG_LEVEL`). |
| app.nodeSelector | object | `{}` | Node selector of the app pods. |
| app.podAnnotations | object | `{}` | Annotations of the app pods. |
| app.podLabels | object | `{}` | Labels of the app pods. |
| app.podSecurityContext | object | `{}` | Security context of the app pod. Used only with `hardeningEnabled: false`. |
| app.preStopSleepSeconds | int | `5` | Seconds the pod waits in `preStop` before the server gets `SIGTERM`. The server stops accepting at once, so this gives the Service time to drop the pod from its endpoints and a rolling update does not produce 502 answers. Needs Kubernetes 1.30. |
| app.replicaCount | int | `1` | Number of app pods. The app is stateless. |
| app.resources | object | `{}` | Resources of the app container. Empty by default. Example: `{requests: {cpu: 20m, memory: 32Mi}, limits: {memory: 64Mi}}`. |
| app.securityContext | object | `{}` | Security context of the app container. Used only with `hardeningEnabled: false`. |
| app.serviceAccountAnnotations | object | `{}` | Annotations of the ServiceAccount. |
| app.serviceAccountCreate | bool | `true` | Create a ServiceAccount for the app. |
| app.serviceAccountName | string | `""` | Name of the ServiceAccount. Empty means the name of the component. |
| app.tolerations | list | `[]` | Tolerations of the app pods. |
| docs.affinity | object | `{}` | Affinity of the docs pods. |
| docs.apiUrl | string | `""` | Public origin of the API as the browser reaches it (`STATIC_SERVER_VAR_API_URL`). The "try it" page of the API reference calls it, so the content security policy of the site allows it. Empty means the public URL of the API, and none when the API has no public URL. |
| docs.behindTlsProxy | bool | `true` | Tell the server that a proxy ends TLS in front of it, so it sends `Strict-Transport-Security` (`STATIC_SERVER_BEHIND_TLS_PROXY`). |
| docs.enabled | bool | `false` | Deploy the documentation site. It is the docs image, built on static-server. With a host, the app links to it unless `app.docsUrl` is set. |
| docs.extraEnv | list | `[]` | More environment variables of the docs server, in the form of a container `env` list. An entry may use `valueFrom`. |
| docs.extraVolumeMounts | list | `[]` | More volume mounts of the docs container. |
| docs.extraVolumes | list | `[]` | More volumes of the docs pod. |
| docs.hardeningEnabled | bool | `true` | Harden the docs pod and container: non-root user 65532, read-only root file system, no privilege escalation, all capabilities dropped, seccomp `RuntimeDefault`. With `false` the chart sets only `podSecurityContext` and `securityContext`. The test pod follows it. |
| docs.imageDigest | string | `""` | Digest of the docs image, for example `sha256:...`. It replaces the tag. |
| docs.imagePullPolicy | string | `"IfNotPresent"` | Pull policy of the docs image. |
| docs.imageRepository | string | `"ghcr.io/ostendorf-cloud/windkraft-docs"` | Repository of the docs image. |
| docs.imageTag | string | `""` | Tag of the docs image. Empty means the `appVersion` of the chart. |
| docs.ingressAnnotations | object | `{}` | More annotations of the docs Ingress, added to the ones of `ingressAnnotations`. |
| docs.ingressHost | string | `""` | Host of the docs Ingress and HTTPRoute, for example `docs.example.com`. Empty creates none. |
| docs.ingressPath | string | `""` | Path prefix of the documentation on its host, for example `/docs`. Empty means the root. The site serves itself below this path, so no rewrite is needed. |
| docs.ingressTlsSecret | string | `""` | Name of the TLS Secret of the docs host. Empty adds no TLS block. |
| docs.logLevel | string | `"info"` | Log level: `debug`, `info`, `warn` or `error` (`STATIC_SERVER_LOG_LEVEL`). |
| docs.nodeSelector | object | `{}` | Node selector of the docs pods. |
| docs.podAnnotations | object | `{}` | Annotations of the docs pods. |
| docs.podLabels | object | `{}` | Labels of the docs pods. |
| docs.podSecurityContext | object | `{}` | Security context of the docs pod. Used only with `hardeningEnabled: false`. |
| docs.preStopSleepSeconds | int | `5` | Seconds the pod waits in `preStop` before the server gets `SIGTERM`. The server stops accepting at once, so this gives the Service time to drop the pod from its endpoints and a rolling update does not produce 502 answers. Needs Kubernetes 1.30. |
| docs.replicaCount | int | `1` | Number of docs pods. The site is stateless. |
| docs.resources | object | `{}` | Resources of the docs container. Empty by default. Example: `{requests: {cpu: 20m, memory: 32Mi}, limits: {memory: 64Mi}}`. |
| docs.securityContext | object | `{}` | Security context of the docs container. Used only with `hardeningEnabled: false`. |
| docs.serviceAccountAnnotations | object | `{}` | Annotations of the ServiceAccount. |
| docs.serviceAccountCreate | bool | `true` | Create a ServiceAccount for the docs. |
| docs.serviceAccountName | string | `""` | Name of the ServiceAccount. Empty means the name of the component. |
| docs.tolerations | list | `[]` | Tolerations of the docs pods. |
| fullnameOverride | string | `""` | Replaces the whole resource name prefix. |
| httpRouteEnabled | bool | `false` | Create a Gateway API HTTPRoute for each host. The chart does not create the Gateway. |
| httpRouteParentRefs | list | `[]` | Parent references of the HTTPRoutes, for example `[{name: gateway, namespace: infra}]`. |
| imagePullSecrets | list | `[]` | Names of existing image pull Secrets, for example `[{name: registry-pull}]`. |
| ingressAnnotations | object | `{}` | Annotations of both Ingresses. |
| ingressClassName | string | `""` | Ingress class, for example `nginx` or `traefik`. Empty uses the default class. |
| ingressEnabled | bool | `false` | Create an Ingress for each host. |
| landing.affinity | object | `{}` | Affinity of the landing pods. |
| landing.behindTlsProxy | bool | `true` | Tell the server that a proxy ends TLS in front of it, so it sends `Strict-Transport-Security` (`STATIC_SERVER_BEHIND_TLS_PROXY`). |
| landing.docsUrl | string | `""` | Address of the documentation the page links (`STATIC_SERVER_VAR_DOCS_URL`). Empty means the same address as for the app: `app.docsUrl`, else the host of `docs`, else the address the image was built with. |
| landing.enabled | bool | `false` | Deploy the landing page. It is the landing image, built on static-server. The links on the page are settings of the running image: `landing.docsUrl`, `landing.repositoryUrl` and `legal`. The server writes the public URL (`STATIC_SERVER_PUBLIC_URL`) into canonical links, the sitemap and `robots.txt` at startup. |
| landing.extraEnv | list | `[]` | More environment variables of the landing server, in the form of a container `env` list. An entry may use `valueFrom`. |
| landing.extraVolumeMounts | list | `[]` | More volume mounts of the landing container. |
| landing.extraVolumes | list | `[]` | More volumes of the landing pod. |
| landing.hardeningEnabled | bool | `true` | Harden the landing pod and container: non-root user 65532, read-only root file system, no privilege escalation, all capabilities dropped, seccomp `RuntimeDefault`. With `false` the chart sets only `podSecurityContext` and `securityContext`. The test pod follows it. |
| landing.imageDigest | string | `""` | Digest of the landing image, for example `sha256:...`. It replaces the tag. |
| landing.imagePullPolicy | string | `"IfNotPresent"` | Pull policy of the landing image. |
| landing.imageRepository | string | `"ghcr.io/ostendorf-cloud/windkraft-landing"` | Repository of the landing image. |
| landing.imageTag | string | `""` | Tag of the landing image. Empty means the `appVersion` of the chart. |
| landing.ingressAnnotations | object | `{}` | More annotations of the landing Ingress, added to the ones of `ingressAnnotations`. |
| landing.ingressHost | string | `""` | Host of the landing Ingress and HTTPRoute, for example `windkraft.example.com`. Empty creates none. |
| landing.ingressPath | string | `""` | Path prefix of the landing page on its host. Empty means the root, which is what a landing page needs: its `robots.txt` only counts at the root of a host. |
| landing.ingressTlsSecret | string | `""` | Name of the TLS Secret of the landing host. Empty adds no TLS block. |
| landing.logLevel | string | `"info"` | Log level: `debug`, `info`, `warn` or `error` (`STATIC_SERVER_LOG_LEVEL`). |
| landing.nodeSelector | object | `{}` | Node selector of the landing pods. |
| landing.operator.city | string | `""` | City. |
| landing.operator.contentResponsible | string | `""` | Person responsible for the content. |
| landing.operator.country | string | `""` | Country. The German text shows none. |
| landing.operator.dataProtection | string | `""` | Contact for data protection. |
| landing.operator.email | string | `""` | Email address. |
| landing.operator.name | string | `""` | Name of the operator. |
| landing.operator.phone | string | `""` | Phone number. |
| landing.operator.postalCode | string | `""` | Postal code, as text. |
| landing.operator.register | string | `""` | Register and number of the entry. |
| landing.operator.representative | string | `""` | Person who represents the operator. |
| landing.operator.street | string | `""` | Street and house number. |
| landing.operator.vatId | string | `""` | VAT identification number. |
| landing.podAnnotations | object | `{}` | Annotations of the landing pods. |
| landing.podLabels | object | `{}` | Labels of the landing pods. |
| landing.podSecurityContext | object | `{}` | Security context of the landing pod. Used only with `hardeningEnabled: false`. |
| landing.preStopSleepSeconds | int | `5` | Seconds the pod waits in `preStop` before the server gets `SIGTERM`. The server stops accepting at once, so this gives the Service time to drop the pod from its endpoints and a rolling update does not produce 502 answers. Needs Kubernetes 1.30. |
| landing.privacyCloudflare | bool | `false` | The privacy page describes the delivery through the proxy of Cloudflare. |
| landing.privacyHetznerHosting | bool | `false` | The privacy page says that the site runs on a rented server in the European Union. It names no provider. |
| landing.privacySelfHosting | bool | `false` | The privacy page says that the site runs on your own hardware in Germany. |
| landing.replicaCount | int | `1` | Number of landing pods. The site is stateless. |
| landing.repositoryUrl | string | `""` | Address of the source repository the page links (`STATIC_SERVER_VAR_REPOSITORY_URL`). Empty means the address the image was built with. |
| landing.resources | object | `{}` | Resources of the landing container. Empty by default. Example: `{requests: {cpu: 20m, memory: 32Mi}, limits: {memory: 64Mi}}`. |
| landing.securityContext | object | `{}` | Security context of the landing container. Used only with `hardeningEnabled: false`. |
| landing.serviceAccountAnnotations | object | `{}` | Annotations of the ServiceAccount. |
| landing.serviceAccountCreate | bool | `true` | Create a ServiceAccount for the landing page. |
| landing.serviceAccountName | string | `""` | Name of the ServiceAccount. Empty means the name of the component. |
| landing.tolerations | list | `[]` | Tolerations of the landing pods. |
| legal.imprintUrl | string | `""` | Address of the imprint, an absolute `https` or `http` address (`STATIC_SERVER_VAR_IMPRINT_URL`). Empty means no link. |
| legal.privacyUrl | string | `""` | Address of the privacy policy, an absolute `https` or `http` address (`STATIC_SERVER_VAR_PRIVACY_URL`). Empty means no link. |
| nameOverride | string | `""` | Replaces the chart name in resource names. |
| networkPolicyEnabled | bool | `false` | Create a NetworkPolicy for each component. It limits ingress only. |
| networkPolicyIngressFrom | list | `[]` | Peers that may reach the HTTP ports, in the form of `NetworkPolicy` `from` entries. Empty allows every source. |
| networkPolicyMetricsFrom | list | `[]` | Peers that may reach the metrics ports, in the form of `NetworkPolicy` `from` entries. Empty creates no rule for the ports, so no source may reach them. |
| podDisruptionBudgetEnabled | bool | `false` | Create a PodDisruptionBudget for each component. |
| podDisruptionBudgetMaxUnavailable | int | `1` | Pods that may be unavailable during a voluntary disruption. |
| serviceMonitorEnabled | bool | `false` | Create a ServiceMonitor for each component. It needs the CRD of the Prometheus Operator. |
| serviceMonitorInterval | string | `"30s"` | Scrape interval. |
| serviceMonitorLabels | object | `{}` | Extra labels of the ServiceMonitors, for example the release label the operator selects on. |
| serviceType | string | `"ClusterIP"` | Service type of the two Services that carry the HTTP port. The metrics ports have Services of their own, always of type ClusterIP. |
| testImage.digest | string | `"sha256:7e4453d5b75226300a567e6b7b865d8c0da503d1550bbf5cd57849d69c8d9d4c"` | Digest of the test image. The default pins the tag. Renovate keeps all three values current. |
| testImage.repository | string | `"curlimages/curl"` | Repository of the image of `helm test` for the sites, a small image with `curl`. The check of static-server calls only its own loopback address, so each test container requests the Service of its site with `curl`. |
| testImage.tag | string | `"8.24.0"` | Tag of the test image. |
