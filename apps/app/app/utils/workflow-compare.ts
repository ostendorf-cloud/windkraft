// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'

type Line = Schemas['WorkflowDiffLine']

/** Equal lines that stay open around a change. */
const context = 3

/** A run of lines of a compared section. A closed one holds only equal lines. */
export interface LineBlock {
  closed: boolean
  lines: Line[]
}

/** Splits the lines of a section, so that long equal parts can be closed and a change keeps lines around it. */
export function lineBlocks(lines: readonly Line[]): LineBlock[] {
  const near = lines.map(() => false)
  lines.forEach((line, index) => {
    if (line.kind === 'same') return
    for (let at = index - context; at <= index + context; at += 1) {
      if (at >= 0 && at < lines.length) near[at] = true
    }
  })
  const blocks: LineBlock[] = []
  lines.forEach((line, index) => {
    const closed = !near[index]
    const last = blocks[blocks.length - 1]
    if (last && last.closed === closed) last.lines.push(line)
    else blocks.push({ closed, lines: [line] })
  })
  return blocks
}
