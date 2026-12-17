# Install with Helm

The Helm chart installs the API server and the web app. It does not install a database, and it does not install the runner: a runner is a binary on a host.

## Prerequisites

- A Kubernetes cluster, version 1.28 or newer, and Helm 3.14 or newer.
- PostgreSQL 18 that the cluster can reach, with an empty database and a user that owns it.
- Two host names under one registrable domain, for example `app.example.com` and `api.example.com`. The session cookie is `SameSite=Lax`, so the app and the API must share the domain.
- An Ingress controller or a Gateway API gateway that terminates TLS, and the TLS Secrets for both hosts.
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
  ingressTlsSecret: api-tls
  githubClientId: <client ID of the OAuth App>
  githubClientSecretName: windkraft-github
  databaseUrlSecretName: windkraft-database
  allowedLogins: [octocat]
app:
  ingressHost: app.example.com
  ingressTlsSecret: app-tls
ingressEnabled: true
ingressClassName: traefik
```

Then install a released version from the OCI registry:

```sh
helm install windkraft oci://ghcr.io/ostendorf-cloud/charts/windkraft \
  --version <version> --namespace windkraft --values values.yaml
```

The chart version equals the version of the application and of both images. A hook Job runs `server migrate` before every install and upgrade, so the database schema is current before the new pods start. Check the result with `helm test windkraft --namespace windkraft`.

## Values you must set

| Value | Why |
|---|---|
| `api.databaseUrlSecretName`, `api.databaseUrlSecretKey` | The Secret with the connection string. |
| `api.githubClientId`, `api.githubClientSecretName`, `api.githubClientSecretKey` | The OAuth App. |
| `api.allowedLogins` or `api.allowedGithubIds` | Who may sign in. At least one list. |
| `api.ingressHost` and `app.ingressHost` | The two hosts. They also give the defaults of `api.publicUrl`, `api.allowedHosts`, `api.allowedOrigins` and `app.apiUrl`. |
| `ingressEnabled`, `ingressClassName` and the TLS Secret names | The Ingress, or `httpRouteEnabled` and `httpRouteParentRefs` for a Gateway API gateway. |

Every other setting has a default. The README of the chart in `charts/windkraft/README.md` lists all values with the environment variable each one sets. The settings of the programs are in [Configuration](../reference/configuration.md) and [App image](../reference/app-image.md).

If a proxy sits in front of the Ingress, set `api.clientIpHeader` to the header the proxy fills with the client address, and only when the API is reachable through that proxy alone.

## Upgrade

```sh
helm upgrade windkraft oci://ghcr.io/ostendorf-cloud/charts/windkraft \
  --version <version> --namespace windkraft --values values.yaml
```

## Data on disk

Recordings of runs are kept in the data directory. Set `api.persistenceEnabled: true` to mount a volume at `/data`. The chart creates a claim and keeps it when you uninstall the release. Set `api.persistenceExistingClaim` to use a claim you made, `api.persistenceSize` and `api.persistenceStorageClass` to size the new one.
