# Install with Helm

The Helm chart installs the API server and the web app. It does not install a database, and it does not install the runner: a runner is a binary on a host.

## Prerequisites

- A Kubernetes cluster, version 1.30 or newer, and Helm 3.14 or newer.
- PostgreSQL 18 that the cluster can reach, with an empty database and a user that owns it.
- Two host names under one registrable domain, for example `app.example.com` and `api.example.com`. The session cookie is `SameSite=Lax`, so the app and the API must share the domain.
- An Ingress controller or a Gateway API gateway that terminates TLS, and the TLS Secret for both hosts.
- A GitHub OAuth App with the callback URL `https://api.example.com/api/v1/auth/github/callback`. See [Sign in with GitHub](sign-in-with-github.md).

## Create the Secrets

The chart reads two secrets from Secrets that already exist. It never holds a secret value.

```sh
kubectl create namespace windkraft
kubectl --namespace windkraft create secret generic windkraft-database \
  --from-file=url=./database-url
kubectl --namespace windkraft create secret generic windkraft-github \
  --from-file=client-secret=./github-client-secret
```

The file `database-url` holds the connection string, for example `postgres://windkraft:<password>@db.example.com:5432/windkraft?sslmode=require`. The file `github-client-secret` holds the client secret of the OAuth App.

## Install

Write a values file, `values.yaml`:

```yaml
api:
  ingressHost: api.example.com
  ingressTlsSecret: origin-tls
  githubClientId: <client ID of the OAuth App>
  githubClientSecretName: windkraft-github
  databaseUrlSecretName: windkraft-database
  allowedLogins: [octocat]
app:
  ingressHost: app.example.com
  ingressTlsSecret: origin-tls
ingressEnabled: true
ingressClassName: traefik
```

Then install a released version from the OCI registry:

```sh
helm install windkraft oci://ghcr.io/ostendorf-cloud/charts/windkraft \
  --version <version> --namespace windkraft --values values.yaml
```

The chart version equals the version of the application and of both images. Check the result with `helm test windkraft --namespace windkraft`: it starts a pod that calls the health endpoint of each Service.

The chart and its images are pulled without a pull secret, so the owner of the registry must make the three packages (`windkraft-api`, `windkraft-app` and `charts/windkraft`) public after the first release. GitHub creates them private.

## Values you must set

| Value | Why |
|---|---|
| `api.databaseUrlSecretName`, `api.databaseUrlSecretKey` | The Secret with the connection string. |
| `api.githubClientId`, `api.githubClientSecretName`, `api.githubClientSecretKey` | The OAuth App. |
| `api.allowedLogins` or `api.allowedGithubIds` | Who may sign in. The chart refuses to render when both are empty. |
| `api.ingressHost` and `app.ingressHost` | The two hosts. They also give the defaults of `api.publicUrl`, `api.allowedHosts`, `api.allowedOrigins` and `app.apiUrl`. |
| `ingressEnabled`, `ingressClassName` and the TLS Secret names | The Ingress, or `httpRouteEnabled` and `httpRouteParentRefs` for a Gateway API gateway. |

Every other setting has a default. The README of the chart in `charts/windkraft/README.md` lists all values with the environment variable each one sets. The settings of the programs are in [Configuration](../reference/configuration.md) and [App image](../reference/app-image.md). A setting that reads a file (`..._FILE`) is set through `api.extraEnv`, `api.extraVolumes` and `api.extraVolumeMounts`. `extraEnv` takes entries in the form of a container `env` list, so `valueFrom.secretKeyRef` works.

## One API pod

The API always runs as one pod. The server keeps the connections of the runners, the event bus and the rate limiter of the sign-in in memory, and a second pod would split them. The chart has no replica count for the API and always uses the strategy `Recreate`: during an upgrade the old pod stops before the new one starts, and the API is unavailable for a short time. The app is stateless and has `app.replicaCount`. The app waits `app.preStopSleepSeconds` before it stops, because the file server stops accepting at once, so a rolling update drops no request.

## Data on disk

The server writes the recordings of runs to `/data` (`WINDKRAFT_DATA_DIR`). By default the chart creates a PersistentVolumeClaim for it and keeps the claim when you uninstall the release. Set `api.persistenceExistingClaim` to use a claim you made, `api.persistenceSize` and `api.persistenceStorageClass` to size the new one. With `api.persistenceEnabled: false` the chart mounts an `emptyDir` instead, and the recordings are lost when the pod restarts.

## Migrations, upgrades and rollbacks

A hook Job runs `server migrate` before every install and upgrade. Its time limit is `api.migrationDeadlineSeconds` (240 seconds by default, below the five minutes of `helm --wait`). It takes the node selector, tolerations, affinity, labels and annotations of the API.

- A rollback with `helm rollback` does not revert a migration. The database keeps the new schema, and the old version runs against it.
- During an upgrade the old pod runs against the new schema until it stops, so a release must keep its migration compatible with the version before it.

## Behind Cloudflare on k3s with Traefik

This is the setup the chart was written for: k3s with its bundled Traefik, and Cloudflare in front of it.

```yaml
api:
  ingressHost: api.example.com
  ingressTlsSecret: origin-cert
  githubClientId: <client ID>
  githubClientSecretName: windkraft-github
  databaseUrlSecretName: windkraft-database
  allowedLogins: [octocat]
  # The rate limit of the sign-in counts per client. Cloudflare sets this header.
  clientIpHeader: CF-Connecting-IP
app:
  ingressHost: app.example.com
  ingressTlsSecret: origin-cert
ingressEnabled: true
ingressClassName: traefik
networkPolicyEnabled: true
# Traefik runs in kube-system on k3s.
networkPolicyIngressFrom:
  - namespaceSelector:
      matchLabels:
        kubernetes.io/metadata.name: kube-system
    podSelector:
      matchLabels:
        app.kubernetes.io/name: traefik
```

- **Client address.** Set `api.clientIpHeader: CF-Connecting-IP` only when nothing but Cloudflare can reach the origin. Otherwise a client sets the header itself and chooses its own address. Close the origin to other traffic: allow only Cloudflare on the firewall of the server, or use authenticated origin pulls, so Traefik accepts only requests with the Cloudflare client certificate.
- **One certificate.** Create one origin certificate Secret in the namespace that lists both hosts (or `*.example.com`) and name it in both `ingressTlsSecret` values.
- **Long connections.** Cloudflare closes an idle connection after 100 seconds, including websockets and event streams. The app reconnects when the stream ends.
- **Event stream.** Traefik does not buffer responses unless you add its `buffering` middleware, and it flushes a streaming response as it is written (the documented flush interval is 100 ms for other responses), so the event stream needs no annotation. Do not add a buffering middleware to the API route.
- **Metrics.** The metrics ports are on their own Services, `<release>-windkraft-api-metrics` and `<release>-windkraft-app-metrics`, of type `ClusterIP`. Publish the HTTP Services only. Set `serviceMonitorEnabled: true` when the Prometheus Operator is there.

With `networkPolicyEnabled: true` the chart allows the pod of `helm test` to reach the HTTP ports and the sources you list in `networkPolicyIngressFrom` and `networkPolicyMetricsFrom`. An empty list allows every source for that port.

## Verify a release

Images, runner archives and the chart are signed with keyless `cosign`. The signer is the release workflow of this repository on the default branch.

```sh
IDENTITY=https://github.com/ostendorf-cloud/windkraft/.github/workflows/release.yaml@refs/heads/main
ISSUER=https://token.actions.githubusercontent.com

cosign verify ghcr.io/ostendorf-cloud/windkraft-api:<version> \
  --certificate-identity "$IDENTITY" --certificate-oidc-issuer "$ISSUER"
cosign verify ghcr.io/ostendorf-cloud/charts/windkraft:<version> \
  --certificate-identity "$IDENTITY" --certificate-oidc-issuer "$ISSUER"
cosign verify-blob --bundle windkraft-runner_<version>_linux_amd64.tar.gz.sigstore.json \
  --certificate-identity "$IDENTITY" --certificate-oidc-issuer "$ISSUER" \
  windkraft-runner_<version>_linux_amd64.tar.gz
```

Each image carries an SBOM for each platform, built into the image index. The signature of the index covers them. Read one with:

```sh
docker buildx imagetools inspect ghcr.io/ostendorf-cloud/windkraft-api:<version> \
  --format '{{ json .SBOM }}'
```

## Upgrade

```sh
helm upgrade windkraft oci://ghcr.io/ostendorf-cloud/charts/windkraft \
  --version <version> --namespace windkraft --values values.yaml
```
