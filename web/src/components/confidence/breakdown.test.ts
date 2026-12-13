import { describe, expect, it } from 'vitest'
import { parseBreakdown } from './types'

const current = { knowledge_source: 20, reasoning: 40, context: 60, uncertainty: 85 }

describe('parseBreakdown', () => {
  it('does not invent a history dimension', () => {
    expect(parseBreakdown(current)).toEqual(current)
  })

  it('keeps the history recorded with an older answer', () => {
    expect(parseBreakdown({ ...current, history: 75 })).toEqual({ ...current, history: 75 })
  })
})
