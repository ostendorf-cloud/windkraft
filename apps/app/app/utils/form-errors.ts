// SPDX-License-Identifier: Elastic-2.0

import { ApiError, fieldErrorCodes } from '@windkraft/api-client'
import { errorMessageKey } from './error-code'

const knownFieldCodes: readonly string[] = fieldErrorCodes

/** The message key of a field error code. An unknown code gets the generic message. */
export function fieldMessageKey(code: string): string {
  return knownFieldCodes.includes(code) ? `errors.field.${code}` : 'errors.field.unknown'
}

/** What a failed request tells the person: one message, and one message per field. */
export interface Failure {
  /** The error code of the API, `network` when the server did not answer. */
  code: string
  messageKey: string
  /** The message key per field path, for example `title`. */
  fields: Record<string, string>
}

export function describeFailure(error: unknown): Failure {
  if (error instanceof ApiError) {
    const fields: Record<string, string> = {}
    for (const item of error.problem?.errors ?? []) {
      fields[item.field] ??= fieldMessageKey(item.code)
    }
    return { code: error.code, messageKey: errorMessageKey(error.code), fields }
  }
  return { code: 'network', messageKey: 'errors.network', fields: {} }
}

/**
 * The text of a failed request. A `conflict` or `invalid_state` carries the reason of the server in
 * `detail`, for example a delivery target that is not ready. It follows one message for both codes,
 * so that "reload and try again" shows only for a `conflict` without a reason.
 */
export function failureText(error: unknown, t: (key: string) => string): string {
  const failure = describeFailure(error)
  const detail = error instanceof ApiError ? error.problem?.detail : undefined
  const refused = failure.code === 'conflict' || failure.code === 'invalid_state'
  return refused && detail ? `${t('errors.code.invalid_state')} ${detail}` : t(failure.messageKey)
}
