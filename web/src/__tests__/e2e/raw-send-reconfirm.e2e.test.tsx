import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render as tlRender, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import App from '@/App'
import { setMockHandlers } from '@/test/mocks/wails'
import { useSettingsStore } from '@/stores/settingsStore'

/** 升级前已把脱敏设为关闭的用户，需要看到一次高危确认 */
describe('E2E: 老用户补充确认关闭脱敏', () => {
  const save = vi.fn<(level: string) => Promise<void>>()
  const dialog = () => screen.queryByRole('alertdialog')

  beforeEach(() => {
    save.mockReset().mockResolvedValue(undefined)
    setMockHandlers({ GetDesensitizationLevel: async () => 'off', SetDesensitizationLevel: save })
    useSettingsStore.setState({ desensitizationLevel: 'off', rawSendAcknowledged: false })
  })

  it('确认保持关闭后不再询问', async () => {
    const user = userEvent.setup()
    const first = tlRender(<App />)

    await user.click(await screen.findByRole('button', { name: '我了解风险，仍要关闭' }))
    await waitFor(() => expect(dialog()).not.toBeInTheDocument())
    expect(save).toHaveBeenCalledWith('off')
    first.unmount()

    tlRender(<App />)
    await new Promise((r) => setTimeout(r, 50))
    expect(dialog()).not.toBeInTheDocument()
  })

  it('改用标准脱敏则写回后端', async () => {
    const user = userEvent.setup()
    tlRender(<App />)

    await user.click(await screen.findByRole('button', { name: '改用标准脱敏' }))

    expect(save).toHaveBeenCalledWith('standard')
    await waitFor(() => expect(dialog()).not.toBeInTheDocument())
    expect(useSettingsStore.getState().desensitizationLevel).toBe('standard')
  })

  it('保存失败时保留询问', async () => {
    save.mockRejectedValue(new Error('disk'))
    const user = userEvent.setup()
    tlRender(<App />)

    await user.click(await screen.findByRole('button', { name: '我了解风险，仍要关闭' }))

    await waitFor(() => expect(save).toHaveBeenCalled())
    expect(dialog()).toBeInTheDocument()
    expect(useSettingsStore.getState().rawSendAcknowledged).toBe(false)
  })
})
