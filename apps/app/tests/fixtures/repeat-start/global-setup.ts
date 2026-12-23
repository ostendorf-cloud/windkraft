// SPDX-License-Identifier: Elastic-2.0

import { ownServer } from '../../../e2e/own-server.ts'

export default async function () {
  await ownServer(`http://127.0.0.1:${process.env.E2E_REPEAT_PORT}`)
}
