// SPDX-License-Identifier: Elastic-2.0

/**
 * Declares a message key that the code passes on through a variable. It returns the key as it is.
 * `check:web-i18n` reads the argument: the key must exist, and it counts as used.
 */
export function messageKey<T extends string>(key: T): T {
  return key
}
