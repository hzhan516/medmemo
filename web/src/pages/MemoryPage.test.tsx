import { beforeEach, describe, expect, it, vi } from 'vitest'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryPage } from './MemoryPage'
import { resetWailsMock, setMockHandlers } from '@/test/mocks/wails'

describe('MemoryPage failed extractions', () => {
  beforeEach(() => {
    resetWailsMock()
  })

  it('reports messages that could not be extracted and lets the user retry', async () => {
    let failed = 2
    setMockHandlers({
      QueryMemories: async () => [],
      GetMemoryStats: async () => ({ total: 0, approved: 0, rejected: 0, pending: 0, failed }),
      RetryFailedExtractions: async () => {
        failed = 0
      },
    })
    render(<MemoryPage />)

    expect(await screen.findByText(/2 条消息未能提取记忆/)).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: '重试' }))
    expect(screen.queryByText(/未能提取记忆/)).not.toBeInTheDocument()
  })

  it('stays quiet when nothing failed', async () => {
    setMockHandlers({ QueryMemories: async () => [] })
    render(<MemoryPage />)
    await screen.findByText('暂无记忆')
    expect(screen.queryByText(/未能提取记忆/)).not.toBeInTheDocument()
  })
})

const record = {
  fact_id: 'f1', subject: '用户', predicate: '体重是', object: '70公斤', confidence: 0.9,
  status: 'approved', is_sensitive: false, created_at: 0, fact_type: 'measurement',
}

describe('MemoryPage curation', () => {
  beforeEach(() => {
    resetWailsMock()
  })

  it('sends the chosen type and sort order to the backend', async () => {
    const queries: unknown[] = []
    setMockHandlers({
      QueryMemories: async (q: unknown) => {
        queries.push(q)
        return []
      },
    })
    render(<MemoryPage />)

    await userEvent.selectOptions(await screen.findByLabelText('类别'), 'allergy')
    await userEvent.selectOptions(screen.getByLabelText('排序'), 'confidence')

    expect(queries.at(-1)).toMatchObject({ fact_type: 'allergy', sort_by: 'confidence', status: '' })
  })

  it('shows where a record came from and what it used to say, and saves an edit', async () => {
    const edits: unknown[] = []
    setMockHandlers({
      QueryMemories: async () => [record],
      GetMemorySources: async () => [{ conversation_id: 'c1', content: '我现在70公斤', said_at: 0 }],
      GetMemoryHistory: async () => [{ ...record, object: '68公斤', replaced_at: 0 }],
      UpdateMemory: async (_id: unknown, edit: unknown) => {
        edits.push(edit)
        return { ...record, object: '72公斤' }
      },
    })
    render(<MemoryPage />)

    await userEvent.click(await screen.findByRole('button', { name: '查看' }))
    expect(await screen.findByText('我现在70公斤')).toBeInTheDocument()
    expect(screen.getByText(/用户 体重是 68公斤/)).toBeInTheDocument()

    await userEvent.click(screen.getByRole('button', { name: '编辑' }))
    const object = screen.getByLabelText('宾语')
    await userEvent.clear(object)
    await userEvent.type(object, '72公斤')
    await userEvent.click(screen.getByRole('button', { name: '保存' }))

    expect(edits).toEqual([expect.objectContaining({ object: '72公斤', confidence: 0.9, fact_type: 'measurement' })])
    expect(await screen.findByText('72公斤')).toBeInTheDocument()
  })
})

describe('MemoryPage recycle bin', () => {
  beforeEach(() => {
    resetWailsMock()
  })

  it('lists deleted records and lets the user bring one back', async () => {
    let deleted = [record]
    const restored: unknown[] = []
    setMockHandlers({
      GetDeletedMemories: async () => deleted,
      RestoreMemory: async (id: unknown) => {
        restored.push(id)
        deleted = []
      },
    })
    render(<MemoryPage />)

    await userEvent.click(await screen.findByRole('button', { name: '回收站' }))
    await userEvent.click(await screen.findByRole('button', { name: '恢复' }))

    expect(restored).toEqual(['f1'])
    expect(await screen.findByText('回收站是空的')).toBeInTheDocument()
  })

  it('lets the user choose how long deleted records are kept, warning before shortening', async () => {
    const saved: unknown[] = []
    const asked: string[] = []
    vi.spyOn(window, 'confirm').mockImplementation((message) => {
      asked.push(String(message))
      return true
    })
    setMockHandlers({ SetMemoryTrashDays: async (days: unknown) => { saved.push(days) } })
    render(<MemoryPage />)

    await userEvent.click(await screen.findByRole('button', { name: '回收站' }))
    const select = await screen.findByLabelText('保留时间')
    expect(select).toHaveValue('30')
    await userEvent.selectOptions(select, '90')
    await userEvent.selectOptions(select, '7')

    expect(saved).toEqual([90, 7])
    expect(asked).toEqual([expect.stringContaining('永久删除')])
    vi.restoreAllMocks()
  })
})
