// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import { fileRefusal, fileUrl, isPicture, maxFileBytes, maxMessageFiles } from '../app/utils/chat-files'

describe('the files of a message', () => {
  it('takes a file up to 10 MiB and at most five', () => {
    expect(maxMessageFiles).toBe(5)
    expect(maxFileBytes).toBe(10_485_760)
    expect(fileRefusal({ size: maxFileBytes }, 4)).toBeNull()
    expect(fileRefusal({ size: maxFileBytes + 1 }, 0)).toBe('chat.files.tooLarge')
    expect(fileRefusal({ size: 0 }, 0)).toBe('chat.files.empty')
    expect(fileRefusal({ size: 1 }, 5)).toBe('chat.files.tooMany')
  })

  it('shows only pictures and links the API', () => {
    expect(isPicture('image/webp')).toBe(true)
    expect(isPicture('application/pdf')).toBe(false)
    expect(fileUrl('https://example.com/api/', 'a1')).toBe('https://example.com/api/v1/orchestrator/files/a1')
  })
})
