import { describe, it, expect, beforeEach } from 'vitest'
import { render, screen } from '@/test/render'
import userEvent from '@testing-library/user-event'
import { KnowledgeSearch } from './KnowledgeSearch'
import { resetWailsMock, setMockHandlers } from '@/test/mocks/wails'

const hit = { document_id: 'd1', chunk_id: 'd1-0', title: '血压笔记', snippet: '应限制食盐摄入' }

describe('KnowledgeSearch', () => {
  beforeEach(() => resetWailsMock())

  it('searches on Enter and lists the matches', async () => {
    const asked: unknown[] = []
    setMockHandlers({ SearchKnowledge: async (q: unknown) => { asked.push(q); return [hit] } })
    render(<KnowledgeSearch />)

    await userEvent.type(screen.getByLabelText('搜索知识库'), '血压 NOT 运动{Enter}')

    expect(await screen.findByText('血压笔记')).toBeInTheDocument()
    expect(screen.getByText('应限制食盐摄入')).toBeInTheDocument()
    expect(asked).toEqual(['血压 NOT 运动'])
  })

  it('says when nothing matches and explains a malformed query', async () => {
    let answer: () => unknown[] = () => []
    setMockHandlers({ SearchKnowledge: async () => answer() })
    render(<KnowledgeSearch />)
    const box = screen.getByLabelText('搜索知识库')

    await userEvent.type(box, '作息{Enter}')
    expect(await screen.findByText('没有匹配的内容')).toBeInTheDocument()

    answer = () => { throw new Error('failed to search knowledge base: invalid search expression: missing term') }
    await userEvent.clear(box)
    await userEvent.type(box, '血压 OR{Enter}')
    expect(await screen.findByText(/检索式写法有误/)).toBeInTheDocument()

    answer = () => { throw new Error('database is closed') }
    await userEvent.type(box, '{Enter}')
    expect(await screen.findByText(/搜索失败：.*database is closed/)).toBeInTheDocument()
  })
})
