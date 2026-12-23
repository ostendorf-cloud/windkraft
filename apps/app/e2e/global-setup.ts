// SPDX-License-Identifier: Elastic-2.0

// Runs after the servers answer and before the first test: they must be those of this run
// (own-server.ts).
import { ownServer } from './own-server.ts'

export default async function () {
  await ownServer(`${process.env.E2E_API_URL}/health`)
  await ownServer(`${process.env.E2E_APP_ORIGIN}/config.json`)
}
