// SPDX-License-Identifier: Elastic-2.0

// Runs after the servers answer and before the first test: they must be those of this run
// (e2e/own-server.ts). The addresses are those of the browser, on localhost.
import { ownApi, ownServer, ownStub } from '../e2e/own-server.ts'

export default async function () {
  const api = `http://localhost:${process.env.E2E_API_PORT}`
  await ownApi(api)
  await ownStub(`http://localhost:${process.env.E2E_STUB_PORT}`, `${api}/v1/auth/github/callback`)
  await ownServer(`http://localhost:${process.env.E2E_APP_PORT}/config.json`)
}
