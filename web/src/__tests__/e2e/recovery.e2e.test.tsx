import { describe, it, expect, vi } from 'vitest'
import { render, screen } from '@/test/render'
import userEvent from '@testing-library/user-event'
import { RecoveryPage } from '@/pages/RecoveryPage'
import type { RecoveryApi } from '@/lib/recoveryApi'

function fakeApi(): RecoveryApi {
  const snapshot = { schema: 15, created_at: '2026-01-01T00:00:00Z', created_by: 'v1.1.10', reader: 'v1.1.10-rc.13' }
  return {
    GetRecoveryStatus: vi.fn(async () => ({
      snapshots: [
        { ...snapshot, name: 'good.bak', trusted: true, problem: '' },
        { ...snapshot, name: 'bad.bak', trusted: false, problem: 'no source record' },
      ],
      rolled_back: false,
      notice: '',
      preserved: null,
      startup_error: '',
      data_dir: '/data',
    })),
    PrepareRollback: vi.fn(async () => ({
      token: 't1',
      snapshot: 'good.bak',
      snapshot_time: '2026-01-01T00:00:00Z',
      schema: 15,
      reader: 'v1.1.10-rc.13',
      lost_conversations: 1,
      lost_messages: 2,
      lost_facts: 0,
      preserved_path: '/data/recovery/preserved-1.db',
      retain_until: '2026-02-01T00:00:00Z',
    })),
    ConfirmRollback: vi.fn(async () => {}),
    CancelRollback: vi.fn(async () => {}),
    LeaveRecovery: vi.fn(async () => {}),
    UpgradeAgain: vi.fn(async () => {}),
    QuitRecovery: vi.fn(async () => {}),
  }
}

describe('E2E: 离线恢复', () => {
  it('replaces nothing until the impact is shown and confirmed', async () => {
    const api = fakeApi()
    const user = userEvent.setup()
    render(<RecoveryPage api={api} />)

    const buttons = await screen.findAllByRole('button', { name: '校验并查看影响' })
    expect(buttons[1]).toBeDisabled()
    await user.click(buttons[0])
    expect(screen.getByText(/1 个会话、2 条消息/)).toBeInTheDocument()
    expect(api.ConfirmRollback).not.toHaveBeenCalled()

    await user.click(screen.getByRole('button', { name: '确认回退' }))

    expect(api.ConfirmRollback).toHaveBeenCalledWith('t1')
    expect(screen.getByText('数据库已回退到升级前的版本。')).toBeInTheDocument()
    expect(screen.getByText(/preserved-1\.db/)).toBeInTheDocument()
  })

  it('cancel withdraws the plan', async () => {
    const api = fakeApi()
    const user = userEvent.setup()
    render(<RecoveryPage api={api} />)

    await user.click((await screen.findAllByRole('button', { name: '校验并查看影响' }))[0])
    await user.click(screen.getByRole('button', { name: '取消' }))

    expect(api.CancelRollback).toHaveBeenCalledTimes(1)
    expect(screen.queryByRole('button', { name: '确认回退' })).not.toBeInTheDocument()
  })
})
