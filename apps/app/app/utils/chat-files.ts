// SPDX-License-Identifier: Elastic-2.0

// The rules for the files of a message. The server takes the type of a file from its content, so the
// app does not judge it: it checks what it knows for sure, the size and the number.

export const maxMessageFiles = 5
export const maxFileBytes = 10 * 1024 * 1024
/** What the file dialog of the browser offers first. */
export const fileAccept = 'image/png,image/jpeg,image/webp,application/pdf,text/*,.log,.md'

/** Why a file is not taken, as a message key, or null. `count` is the number of files in the field. */
export function fileRefusal(file: { size: number }, count: number): string | null {
  if (count >= maxMessageFiles) return 'chat.files.tooMany'
  if (file.size === 0) return 'chat.files.empty'
  if (file.size > maxFileBytes) return 'chat.files.tooLarge'
  return null
}

export function isPicture(mediaType: string): boolean {
  return mediaType.startsWith('image/')
}

/** The address of the content of a file in the API. The server answers it as a download. */
export function fileUrl(apiUrl: string, id: string): string {
  return `${apiUrl.replace(/\/$/, '')}/v1/orchestrator/files/${encodeURIComponent(id)}`
}
