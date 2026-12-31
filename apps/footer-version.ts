// SPDX-License-Identifier: Elastic-2.0

export function footerVersion(raw: string | undefined, label: (value: string) => string) {
  const value = raw?.trim()
  if (!value) return
  const release = /^v?\d+\.\d+\.\d+(?:-[\w.-]+)?(?:\+[\w.-]+)?$/.test(value) && !value.includes('-main.')
  const kind: 'build' | 'release' = release ? 'release' : 'build'
  return { kind, value, label: label(value) }
}
