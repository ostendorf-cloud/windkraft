// SPDX-License-Identifier: Elastic-2.0

// The ways to run windkraft that exist today, and the snippets the page shows for them. Every
// snippet is a code block of the documentation or of CONTRIBUTING, letter for letter. The test
// tests/install.test.ts reads those files and fails when a snippet drifts.

export const installWays = ['helm', 'runner', 'brew', 'local'] as const
export type InstallWay = (typeof installWays)[number]
export const defaultWay: InstallWay = 'helm'

/** The install command of each way, for the hero. */
export const installCommands: Record<InstallWay, string> = {
  helm:
    'helm install windkraft oci://ghcr.io/ostendorf-cloud/charts/windkraft \\\n' +
    '  --version <version> --namespace windkraft --values values.yaml',
  runner:
    'windkraft-runner check\n' +
    'windkraft-runner run --server https://api.example.com --token-file /etc/windkraft-runner/token',
  brew: 'brew install ostendorf-cloud/tap/windkraft-runner',
  local: 'mise install\n' + 'task up',
}

export interface Snippet {
  /** The name of the file the snippet is shown as. */
  file: string
  language: 'sh' | 'yaml'
  code: string
}

const secrets: Snippet = {
  file: 'shell',
  language: 'sh',
  code:
    'kubectl create namespace windkraft\n' +
    'kubectl --namespace windkraft create secret generic windkraft-database \\\n' +
    '  --from-file=url=./database-url\n' +
    'kubectl --namespace windkraft create secret generic windkraft-github \\\n' +
    '  --from-file=client-secret=./github-client-secret',
}

export const valuesVariants = ['hosts', 'paths'] as const
export type ValuesVariant = (typeof valuesVariants)[number]

/** The values file of the chart, once with one host for each component and once with one host and paths. */
export const valuesFiles: Record<ValuesVariant, Snippet> = {
  hosts: {
    file: 'values.yaml',
    language: 'yaml',
    code:
      'api:\n' +
      '  ingressHost: api.example.com\n' +
      '  ingressTlsSecret: origin-tls\n' +
      '  githubClientId: <client ID of the OAuth App>\n' +
      '  githubClientSecretName: windkraft-github\n' +
      '  databaseUrlSecretName: windkraft-database\n' +
      '  allowedLogins: [octocat]\n' +
      'app:\n' +
      '  ingressHost: app.example.com\n' +
      '  ingressTlsSecret: origin-tls\n' +
      'ingressEnabled: true\n' +
      'ingressClassName: traefik',
  },
  paths: {
    file: 'values.yaml',
    language: 'yaml',
    code:
      'api:\n' +
      '  ingressHost: example.com\n' +
      '  ingressPath: /api\n' +
      '  ingressTlsSecret: origin-tls\n' +
      'app:\n' +
      '  ingressHost: example.com\n' +
      '  ingressPath: /app\n' +
      '  ingressTlsSecret: origin-tls\n' +
      'docs:\n' +
      '  enabled: true\n' +
      '  ingressHost: example.com\n' +
      '  ingressPath: /docs\n' +
      '  ingressTlsSecret: origin-tls\n' +
      'landing:\n' +
      '  enabled: true\n' +
      '  ingressHost: example.com\n' +
      '  ingressTlsSecret: origin-tls',
  },
}

export const helmSecrets = secrets

export const runnerToken: Snippet = {
  file: 'shell',
  language: 'sh',
  code: 'install -d -m 0700 /etc/windkraft-runner\n' + '(umask 077; cat > /etc/windkraft-runner/token)',
}

export const localSignIn = 'http://localhost:8080/v1/auth/github/login'

/** Where each snippet comes from, for the test. Paths are relative to the repository root. */
export const snippetSources: { snippet: string; files: string[] }[] = [
  { snippet: installCommands.helm, files: ['docs/02.guides/2.install-with-helm.md'] },
  { snippet: 'windkraft-runner check', files: ['docs/02.guides/3.run-a-runner.md'] },
  {
    snippet: installCommands.runner.split('\n')[1] ?? '',
    files: ['docs/02.guides/3.run-a-runner.md'],
  },
  { snippet: installCommands.brew, files: ['docs/02.guides/3.run-a-runner.md'] },
  { snippet: installCommands.local, files: ['CONTRIBUTING.md'] },
  { snippet: helmSecrets.code, files: ['docs/02.guides/2.install-with-helm.md'] },
  { snippet: valuesFiles.hosts.code, files: ['docs/02.guides/2.install-with-helm.md'] },
  { snippet: valuesFiles.paths.code, files: ['docs/02.guides/2.install-with-helm.md'] },
  { snippet: runnerToken.code, files: ['docs/02.guides/3.run-a-runner.md'] },
]
