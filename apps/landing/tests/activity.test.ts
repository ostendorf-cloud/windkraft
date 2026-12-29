// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it, vi } from 'vitest'
import { collectActivity } from '../scripts/refresh-activity.ts'
import { formatActivityCount } from '../shared/activity.ts'

function searchPage(total: number, repositories: string[], incomplete = false) {
  return Response.json({
    total_count: total,
    incomplete_results: incomplete,
    items: repositories.map((name) => ({ repository_url: `https://api.github.com/repos/example/${name}` })),
  })
}

describe('landing activity', () => {
  it('scopes the search to public merged Windkraft branches and deduplicates repositories across pages', async () => {
    const request = vi
      .fn<typeof fetch>()
      .mockResolvedValueOnce(searchPage(102, Array<string>(100).fill('alpha')))
      .mockResolvedValueOnce(searchPage(102, ['alpha', 'beta']))

    await expect(collectActivity('example', request)).resolves.toEqual({
      mergedPullRequests: 102,
      repositories: 2,
    })
    expect(request.mock.calls.map(([url]) => new URL(String(url)).searchParams.get('q'))).toEqual(
      Array<string>(2).fill('user:example is:pr is:merged is:public head:windkraft/'),
    )
  })

  it('keeps the complete pull request count if GitHub cannot return all repository results', async () => {
    const request = vi
      .fn<typeof fetch>()
      .mockResolvedValueOnce(searchPage(102, Array<string>(100).fill('alpha')))
      .mockResolvedValueOnce(searchPage(102, ['alpha'], true))

    await expect(collectActivity('example', request)).resolves.toEqual({ mergedPullRequests: 102 })
  })

  it('omits all figures for an incomplete first page or an unconfigured owner', async () => {
    const request = vi.fn<typeof fetch>().mockResolvedValueOnce(searchPage(12, ['alpha'], true))
    await expect(collectActivity('', request)).resolves.toEqual({})
    expect(request).not.toHaveBeenCalled()
    await expect(collectActivity('example', request)).resolves.toEqual({})
  })

  it('rounds down to tens, keeps small counts, and uses the active locale', () => {
    expect(formatActivityCount(384, 'en-US')).toBe('380+')
    expect(formatActivityCount(1234, 'de-DE')).toBe('1.230+')
    expect(formatActivityCount(7, 'en-US')).toBe('7')
    expect(formatActivityCount(0, 'en-US')).toBe('')
    expect(formatActivityCount(undefined, 'en-US')).toBe('')
  })
})
