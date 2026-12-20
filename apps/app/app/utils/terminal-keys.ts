// SPDX-License-Identifier: Elastic-2.0

// What a key sends to the terminal of an agent that waits for input at start. The server takes at most
// 256 bytes in a frame, so a paste goes out in pieces.

export interface KeyLike {
  key: string
  ctrlKey: boolean
  altKey: boolean
  metaKey: boolean
}

/** The most bytes of one frame of input. */
export const maxInputBytes = 256

const named: Record<string, string> = {
  Enter: '\r',
  Backspace: '\x7f',
  Escape: '\x1b',
  ArrowUp: '\x1b[A',
  ArrowDown: '\x1b[B',
  ArrowRight: '\x1b[C',
  ArrowLeft: '\x1b[D',
  Home: '\x1b[H',
  End: '\x1b[F',
  Delete: '\x1b[3~',
}

/**
 * The bytes of a key press, or `null` when the key sends nothing: a modifier on its own, a shortcut
 * of the browser, Tab (it keeps moving the focus, so the keyboard is never trapped) and every key the
 * terminal has no byte for.
 */
export function keyBytes(event: KeyLike): string | null {
  if (event.metaKey) return null
  if (event.ctrlKey && !event.altKey) {
    // Ctrl and a letter is the control character: Ctrl+C is 0x03.
    if (/^[a-zA-Z]$/.test(event.key)) return String.fromCharCode(event.key.toUpperCase().charCodeAt(0) - 64)
    return null
  }
  const text = named[event.key]
  if (text !== undefined) return event.altKey ? `\x1b${text}` : text
  if ([...event.key].length === 1) return event.altKey ? `\x1b${event.key}` : event.key
  return null
}

/** Cuts a text into pieces of at most `maxInputBytes` bytes of UTF-8, never inside a character. */
export function inputPieces(text: string): string[] {
  const encoder = new TextEncoder()
  const pieces: string[] = []
  let current = ''
  let size = 0
  for (const char of text) {
    const n = encoder.encode(char).length
    if (size + n > maxInputBytes) {
      pieces.push(current)
      current = ''
      size = 0
    }
    current += char
    size += n
  }
  if (current) pieces.push(current)
  return pieces
}
