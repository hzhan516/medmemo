import { beforeEach, describe, expect, it } from 'vitest'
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
      GetMemories: async () => [],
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
    setMockHandlers({ GetMemories: async () => [] })
    render(<MemoryPage />)
    await screen.findByText('暂无记忆')
    expect(screen.queryByText(/未能提取记忆/)).not.toBeInTheDocument()
  })
})
