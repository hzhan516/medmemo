import { describe, it, expect, beforeEach } from 'vitest'
import { render, screen, waitFor } from '@/test/render'
import userEvent from '@testing-library/user-event'
import { MemoryRecallSetting } from './MemoryRecallSetting'
import { resetWailsMock, setMockHandlers } from '@/test/mocks/wails'

describe('MemoryRecallSetting', () => {
  beforeEach(() => resetWailsMock())

  it('shows the current number and saves a new one', async () => {
    const saved: unknown[] = []
    setMockHandlers({
      GetMemoryRecallLimit: async () => 2,
      SetMemoryRecallLimit: async (n: unknown) => { saved.push(n) },
    })
    render(<MemoryRecallSetting />)
    const select = screen.getByLabelText('每次带入记忆')
    await waitFor(() => expect(select).toHaveValue('2'))

    await userEvent.selectOptions(select, '1')

    expect(saved).toEqual([1])
    expect(select).toHaveValue('1')
    expect(screen.getByText(/过敏记录始终带上/)).toBeInTheDocument()
  })

  it('keeps the old value and reports a failed save', async () => {
    setMockHandlers({
      GetMemoryRecallLimit: async () => 3,
      SetMemoryRecallLimit: async () => { throw new Error('disk full') },
    })
    render(<MemoryRecallSetting />)
    const select = screen.getByLabelText('每次带入记忆')
    await waitFor(() => expect(select).toHaveValue('3'))

    await userEvent.selectOptions(select, '1')

    expect(await screen.findByText(/保存失败/)).toBeInTheDocument()
    expect(select).toHaveValue('3')
  })
})
