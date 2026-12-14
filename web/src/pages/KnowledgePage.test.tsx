import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, waitFor } from '@/test/render'
import userEvent from '@testing-library/user-event'
import { KnowledgePage } from './KnowledgePage'
import { resetWailsMock, setMockHandlers } from '@/test/mocks/wails'

const job = (status: string, processed: number) => ({
  job_id: 'j1', file_name: 'a.md', status, total: 64, processed,
})

describe('KnowledgePage', () => {
  beforeEach(() => {
    resetWailsMock()
    vi.useFakeTimers({ shouldAdvanceTime: true })
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('renders the knowledge base management page', () => {
    render(<KnowledgePage />)
    expect(screen.getByText('知识库管理')).toBeInTheDocument()
    expect(screen.getByText('导入文件')).toBeInTheDocument()
  })

  it('imports several files, shows progress and stops polling when they finish', async () => {
    const queued: unknown[] = []
    let jobs: unknown[] = []
    let polls = 0
    setMockHandlers({
      SelectKnowledgeFiles: async () => ['/tmp/a.md', '/tmp/scan.pdf'],
      QueueKnowledgeImports: async (paths: unknown) => {
        queued.push(paths)
        jobs = [job('pending', 32)]
        return [job('pending', 0), { job_id: '', file_name: 'scan.pdf', status: 'error', total: 0, processed: 0, error: '不支持的格式' }]
      },
      ListKnowledgeImports: async () => {
        polls++
        return jobs
      },
    })
    render(<KnowledgePage />)

    await userEvent.click(screen.getByText('导入文件'))

    expect(queued).toEqual([['/tmp/a.md', '/tmp/scan.pdf']])
    expect(await screen.findByText(/不支持的格式/)).toBeInTheDocument()
    expect(await screen.findByText(/50%/)).toBeInTheDocument()

    jobs = [job('indexed', 64)]
    await vi.advanceTimersByTimeAsync(1500)
    expect(await screen.findByText('已完成')).toBeInTheDocument()

    const finished = polls
    await vi.advanceTimersByTimeAsync(5000)
    expect(polls).toBe(finished)
  })

  it('shows an import left over from the last run and lets the user cancel it', async () => {
    const cancelled: unknown[] = []
    let status = 'pending'
    setMockHandlers({
      ListKnowledgeImports: async () => [job(status, 16)],
      CancelKnowledgeImport: async (id: unknown) => {
        cancelled.push(id)
        status = 'cancelled'
      },
    })
    render(<KnowledgePage />)

    await userEvent.click(await screen.findByRole('button', { name: '取消导入' }))

    expect(cancelled).toEqual(['j1'])
    await vi.advanceTimersByTimeAsync(1500)
    await waitFor(() => expect(screen.getByText('已取消')).toBeInTheDocument())
  })
})
