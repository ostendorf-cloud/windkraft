// SPDX-License-Identifier: Elastic-2.0

import {
  defaultWay,
  installWays,
  valuesVariants,
  type InstallWay,
  type ValuesVariant,
} from '../../shared/install'

const wayKey = 'windkraft_install_way'
const variantKey = 'windkraft_values_variant'

function read(key: string): string | null {
  try {
    return localStorage.getItem(key)
  } catch {
    return null
  }
}

function write(key: string, value: string) {
  try {
    localStorage.setItem(key, value)
  } catch {
    // Storage can be blocked. The choice then holds until the page closes.
  }
}

// The way to run windkraft and the variant of the values file. The prerendered page shows the
// defaults. After mount the stored choice replaces them, and every example on the page follows.
export function useInstallWay() {
  const way = useState<InstallWay>('install-way', () => defaultWay)
  const variant = useState<ValuesVariant>('values-variant', () => valuesVariants[0])

  function chooseWay(value: string) {
    if (!(installWays as readonly string[]).includes(value)) return
    way.value = value as InstallWay
    write(wayKey, value)
  }
  function chooseVariant(value: string) {
    if (!(valuesVariants as readonly string[]).includes(value)) return
    variant.value = value as ValuesVariant
    write(variantKey, value)
  }
  function restore() {
    const storedWay = read(wayKey)
    if (storedWay) chooseWay(storedWay)
    const storedVariant = read(variantKey)
    if (storedVariant) chooseVariant(storedVariant)
  }
  return { way, variant, chooseWay, chooseVariant, restore }
}
