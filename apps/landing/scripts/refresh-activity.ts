// SPDX-License-Identifier: Elastic-2.0

import { mkdir, writeFile } from 'node:fs/promises'
import type { Activity } from '../shared/activity.ts'

interface SearchPage {
  total_count: number
  incomplete_results: boolean
  items: { repository_url: string }[]
}

export async function collectActivity(owner: string, request = fetch): Promise<Activity> {
  if (!owner) return {}
  if (!/^[a-z\d][a-z\d-]{0,38}$/i.test(owner)) throw new Error('Invalid GitHub owner')

  const signal = AbortSignal.timeout(20_000)
  const pageSize = 100
  const url = new URL('https://api.github.com/search/issues')
  url.searchParams.set('q', `user:${owner} is:pr is:merged is:public head:windkraft/`)
  url.searchParams.set('per_page', String(pageSize))

  async function search(page: number): Promise<SearchPage> {
    url.searchParams.set('page', String(page))
    const result = await request(url, {
      headers: { Accept: 'application/vnd.github+json' },
      signal,
    })
    if (!result.ok) throw new Error(`GitHub search returned HTTP ${result.status}`)
    const body = (await result.json()) as SearchPage
    if (
      body.incomplete_results !== false ||
      !Number.isSafeInteger(body.total_count) ||
      body.total_count < 0 ||
      !Array.isArray(body.items)
    ) {
      throw new Error('GitHub returned an incomplete search result')
    }
    return body
  }

  const activity: Activity = {}
  try {
    const first = await search(1)
    activity.mergedPullRequests = first.total_count
    // GitHub Search only exposes the first 1,000 matches. A larger search still has a total.
    if (first.total_count > 1000) return activity
    const found = new Set(first.items.map((item) => item.repository_url))
    const pages = Math.ceil(first.total_count / pageSize)
    for (let page = 2; page <= pages; page++) {
      const result = await search(page)
      for (const item of result.items) found.add(item.repository_url)
    }
    if (found.size > 0) activity.repositories = found.size
  } catch (error) {
    console.warn('Landing activity refresh:', error instanceof Error ? error.message : error)
  }
  return activity
}

if (import.meta.main) {
  const snapshot = await collectActivity(process.argv[2] ?? '')
  const directory = new URL('../.tmp/', import.meta.url)
  await mkdir(directory, { recursive: true })
  await writeFile(new URL('activity.json', directory), JSON.stringify(snapshot) + '\n')
}
