import { describe, expect, it } from 'vitest'
import { render, screen } from '@testing-library/react'
import { ConfidencePanel } from './ConfidencePanel'
import type { ConfidenceResult } from './types'

const result: ConfidenceResult = {
  overallScore: 60,
  level: 'C',
  breakdown: { knowledge_source: 20, reasoning: 40, context: 60, uncertainty: 85 },
  explanation: '',
  suggestion: '',
  missingInfo: [],
}

describe('ConfidencePanel history note', () => {
  it('says why past feedback is not part of the score', () => {
    render(<ConfidencePanel result={result} onSwitchMode={() => {}} currentMode="expanded" />)
    expect(screen.getByText(/历史反馈尚无独立核验，不计入评分/)).toBeInTheDocument()
  })

  it('keeps quiet for an older answer that was scored with it', () => {
    const old = { ...result, breakdown: { ...result.breakdown, history: 75 } }
    render(<ConfidencePanel result={old} onSwitchMode={() => {}} currentMode="expanded" />)
    expect(screen.queryByText(/不计入评分/)).not.toBeInTheDocument()
  })
})
