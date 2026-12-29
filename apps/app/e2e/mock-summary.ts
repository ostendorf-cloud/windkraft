// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'

export function mockSummary(): Schemas['UsageSummary'] {
  const current = {
    eligible: 1,
    measured: 1,
    input: 300,
    cache_read: 0,
    cache_write: 0,
    output: 50,
    average: 350,
  }
  const cost = {
    current,
    previous: { ...current, average: null, eligible: 0, measured: 0 },
    change_percent: null,
  }
  const dates = {
    from: '2026-12-08T00:00:00Z',
    to: '2026-12-15T00:00:00Z',
    previous_from: '2026-12-01T00:00:00Z',
  }
  return {
    ...dates,
    tasks: cost,
    merges: cost,
    unidentified: 0,
    runs: 3,
    reading: [
      { group: 'search', bytes: 12000, runs: 1, commands: 2, measured: 2, partial: 0, largest: 9000 },
    ],
    inventory: [],
    largest: [
      {
        group: 'search',
        bytes: 9000,
        run_id: '0192f0a0-0000-7000-8000-000000000033',
        session_id: '0192f0a0-0000-7000-8000-000000000034',
      },
    ],
    notices: [
      {
        ...dates,
        provider: 'team/claude',
        workflow: '',
        step: 'review',
        cause: 'missing',
        name: 'example@market',
        samples: 10,
        affected: 5,
        current: 0.5,
        previous: null,
        previous_samples: 0,
      },
    ],
  }
}
