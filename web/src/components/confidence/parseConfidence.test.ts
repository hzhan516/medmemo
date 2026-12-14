import { describe, it, expect } from 'vitest'
import { parseConfidence } from './parseConfidence'

describe('parseConfidence', () => {
  it('keeps the cited sources of a stored answer', () => {
    const result = parseConfidence({
      overall_score: 45,
      level: 'D',
      citations: [{ id: 'd', marker: 2, source_type: 'knowledge', chunk_index: 0, title: '笔记', snippet: '原文', score: 0.05 }],
    })

    expect(result?.citations).toEqual([
      expect.objectContaining({ id: 'd', marker: 2, sourceType: 'knowledge', chunkIndex: 0 }),
    ])
  })

  it('treats an unknown level as the lowest and a missing payload as absent', () => {
    expect(parseConfidence({ level: 'Z' })?.level).toBe('E')
    expect(parseConfidence(undefined)).toBeUndefined()
  })
})
