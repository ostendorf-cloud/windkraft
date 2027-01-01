# windkraft-runner

A Windkraft runner inside a Kubernetes cluster, one pod that connects out to the server.

**Homepage:** <https://github.com/ostendorf-cloud/windkraft>

How to install it: [Run a runner in Kubernetes](https://github.com/ostendorf-cloud/windkraft/blob/main/docs/02.guides/13.run-a-runner-in-kubernetes.md).

Three values are required: `serverUrl`, `tokenSecretName` and `loginSecretName`. The chart takes the names of existing Secrets, never a value.

```sh
helm install windkraft-runner oci://ghcr.io/ostendorf-cloud/charts/windkraft-runner \
  --namespace windkraft-runner \
  --set serverUrl=https://api.example.com \
  --set tokenSecretName=runner-token \
  --set loginSecretName=runner-login
```

## No box around an agent

On a Linux host the runner starts each agent in a box, away from the logins of the runner. An unprivileged pod normally cannot create the namespaces a box needs, so the chart sets `WINDKRAFT_RUNNER_ALLOW_WITHOUT_BOUNDARY` to `true`. An agent therefore can read the logins of the pod: the token of the runner, the GitHub token, the signing key and the sign-ins of the agent programs. Give the runner only logins and repositories that you trust every task with.

## Source Code

* <https://github.com/ostendorf-cloud/windkraft>

## Requirements

Kubernetes: `>=1.30.0-0`

## Values

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| additionalAnnotations | object | `{}` | String annotations for every resource and pod template. Resource and chart annotations take precedence. |
| additionalLabels | object | `{}` | String labels for every resource and pod template. Scoped labels override these, and chart labels take precedence. |
| affinity | object | `{}` | Affinity of the pod. |
| allowedRepositories | list | `[]` | Repositories the runner serves, as `owner` or `owner/repository` (`WINDKRAFT_RUNNER_ALLOWED_REPOSITORIES`). Empty means every repository. |
| antigravityEnabled | bool | `false` | Download Antigravity at the start and offer it to runs. |
| claudeEnabled | bool | `true` | Download Claude Code at the start and offer it to runs. With `false` the pod downloads none, removes an earlier download and keeps its sign-in, and the chart sets `WINDKRAFT_RUNNER_CONFIG` to a config file that turns the agent type off. |
| claudeTokenSecretKey | string | `"token"` | Key in that Secret. |
| claudeTokenSecretName | string | `""` | Name of an existing Secret with a token of Claude Code from `claude setup-token`. It becomes `CLAUDE_CODE_OAUTH_TOKEN`. Empty means you sign in inside the pod. Used only with `claudeEnabled`. |
| codexEnabled | bool | `false` | Download Codex at the start and offer it to runs. |
| extraEnv | list | `[]` | More environment variables of the runner, in the form of a container `env` list. An entry may use `valueFrom`. An agent gets only the variables on the list of the runner: name any other one in an entry `WINDKRAFT_RUNNER_AGENT_ENV`, comma separated. |
| fullnameOverride | string | `""` | Replaces the whole resource name prefix. |
| hardeningEnabled | bool | `true` | Harden the pod and its containers: non-root user 65532, read-only root file system, no privilege escalation, all capabilities dropped, seccomp `RuntimeDefault`. With `false` the chart sets only `podSecurityContext` and `securityContext`. |
| imageDigest | string | `""` | Digest of the runner image, for example `sha256:...`. It replaces the tag. |
| imagePullPolicy | string | `"IfNotPresent"` | Pull policy of the runner image. |
| imagePullSecrets | list | `[]` | Names of existing image pull Secrets, for example `[{name: registry-pull}]`. |
| imageRepository | string | `"ghcr.io/ostendorf-cloud/windkraft-runner"` | Repository of the runner image. |
| imageTag | string | `""` | Tag of the runner image. Empty means the `appVersion` of the chart. |
| logLevel | string | `"info"` | Log level of the runner: `debug`, `info`, `warn` or `error`. |
| loginSecretName | string | `""` | Required. Name of the existing Secret with the logins of git and GitHub. It has the keys `git-name`, `git-email`, `gh-token` and `signing-key`, all required. `signing-key` is an OpenSSH private key without a passphrase. The chart never takes a value. |
| nameOverride | string | `""` | Replaces the chart name in resource names. |
| networkPolicyBlockedCidrs | list | `[]` | More IPv4 ranges the pod may not reach, beside the private, shared, loopback, link-local and multicast ones, for example the public address of your home as `203.0.113.7/32`. |
| networkPolicyEnabled | bool | `true` | Create the NetworkPolicy of the pod. Nothing comes in. Out go DNS to the cluster DNS and public IPv4 addresses. It only works with a network plugin that enforces NetworkPolicy. |
| networkPolicyExtraEgress | list | `[]` | More egress rules, in the form of a NetworkPolicy `egress` list, for example for a server with a private address or a DNS cache on the node. |
| nodeSelector | object | `{}` | Node selector of the pod. |
| persistenceExistingClaim | string | `""` | Name of an existing claim. Empty makes the chart create one, which stays after an uninstall. |
| persistenceSize | string | `"50Gi"` | Size of the claim the chart creates. It holds the home of the runner (work directory with the temporary folders of the runs, mise tools, sign-ins) and the agent programs. |
| persistenceStorageClass | string | `""` | Storage class of the claim the chart creates. Empty uses the default class, `"-"` sets an empty class. |
| podAnnotations | object | `{}` | Annotations of the pod. |
| podLabels | object | `{}` | Labels of the pod. |
| podSecurityContext | object | `{}` | Security context of the pod. Used only with `hardeningEnabled: false`. |
| resources | object | `{"limits":{"cpu":"4","ephemeral-storage":"10Gi","memory":"8Gi"},"requests":{"cpu":"1","ephemeral-storage":"1Gi","memory":"4Gi"}}` | Resources of the runner and of the container that prepares the pod. The limits count for all runs together. Set them to fit the slots of the runner. |
| runtimeClassName | string | `""` | RuntimeClass of the pod, for example one with a stronger wall around it. Empty uses the default of the cluster. |
| securityContext | object | `{}` | Security context of both containers. Used only with `hardeningEnabled: false`. |
| serverUrl | string | `""` | Required. Address of the windkraft API, for example `https://api.example.com` (`WINDKRAFT_RUNNER_SERVER`). It must use https. |
| serviceAccountAnnotations | object | `{}` | Annotations of the ServiceAccount. |
| serviceAccountCreate | bool | `true` | Create a ServiceAccount for the runner. It has no rights and its token is never mounted. |
| serviceAccountName | string | `""` | Name of the ServiceAccount. Empty means the name of the release. |
| tmpSize | string | `"8Gi"` | Size limit of `/tmp`, which counts against the temporary disk. Only the runner and programs with a fixed path use it: each run has its `TMPDIR` on the claim. |
| tokenSecretKey | string | `"token"` | Key in that Secret. |
| tokenSecretName | string | `""` | Required. Name of the existing Secret that holds the token of the runner, from "New runner" in the web app. |
| tolerations | list | `[]` | Tolerations of the pod. |
