// SPDX-License-Identifier: Elastic-2.0

// Runs after the server answers and before the first test: it must be that of this run.
import { ownServer } from '../../app/e2e/own-server.ts'

export default async function () {
  await ownServer(`http://127.0.0.1:${process.env.E2E_LANDING_PORT}/en-US`)
}
