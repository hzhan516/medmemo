import { render, screen, fireEvent } from '@testing-library/react'
import { describe, it, expect } from 'vitest'
import { CitationList } from './CitationList'

const citations = [
  { id: 'f1', marker: 1, sourceType: 'memory', title: '健康记录（2026-01-01）', source: '', snippet: '虚构记录', score: 0 },
  { id: 'd', marker: 3, sourceType: 'knowledge', title: '护理笔记', source: 'markdown', snippet: '资料原文', score: 0.0325, chunkIndex: 1 },
]

describe('CitationList', () => {
  it('lists marked sources with their type and score once expanded', () => {
    render(<CitationList citations={citations} />)
    expect(screen.queryByText('护理笔记', { exact: false })).not.toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: '参考来源（2）' }))

    expect(screen.getByText('[1] 健康记录（2026-01-01）')).toBeInTheDocument()
    expect(screen.getByText('个人记忆')).toBeInTheDocument()
    expect(screen.getByText('[3] 护理笔记')).toBeInTheDocument()
    expect(screen.getByText('知识库 · 第 2 段 · 相关性分数 0.033')).toBeInTheDocument()
    expect(screen.getByText('资料原文')).toBeInTheDocument()
  })

  it('only links web addresses, because the address comes from imported material', () => {
    const linked = (url: string) => ({ ...citations[1], url })
    render(<CitationList citations={[{ ...linked('javascript:alert(1)'), marker: 1 }, { ...linked('https://example.com'), marker: 2 }]} />)
    fireEvent.click(screen.getByRole('button', { name: '参考来源（2）' }))

    expect(screen.getAllByRole('link')).toHaveLength(1)
    expect(screen.getByRole('link')).toHaveAttribute('href', 'https://example.com')
  })

  it('renders nothing without citations', () => {
    const { container } = render(<CitationList citations={undefined} />)
    expect(container).toBeEmptyDOMElement()
  })
})
