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

  it('切换到标准失败时保留询问', async () => {
    save.mockRejectedValue(new Error('disk'))
    const user = userEvent.setup()
    tlRender(<App />)

    await user.click(await screen.findByRole('button', { name: '改用标准脱敏' }))

    await waitFor(() => expect(save).toHaveBeenCalled())
    await waitFor(() => expect(dialog()).toBeInTheDocument())
    expect(useSettingsStore.getState().rawSendAcknowledged).toBe(false)
  })

  it('原样写回关闭级别不算确认', async () => {
    tlRender(<App />)
    await screen.findByRole('alertdialog')

    // 安装向导点“下一步”就是这样写回原值的
    await useSettingsStore.getState().setDesensitizationLevel('off')

    expect(useSettingsStore.getState().rawSendAcknowledged).toBe(false)
    expect(dialog()).toBeInTheDocument()
  })

  it('以模态方式弹出，背后界面不可操作', async () => {
    const modal = vi.spyOn(HTMLDialogElement.prototype, 'showModal')
    tlRender(<App />)

    await screen.findByRole('alertdialog')

    expect(modal).toHaveBeenCalled()
  })

  it('重新同意免责声明期间同样先拦下', async () => {
    setMockHandlers({
      GetDesensitizationLevel: async () => 'off',
      GetDisclaimerStatus: async () => ({ required: true, text: '条款', version: 'v1.1' }),
    })
    tlRender(<App />)

    expect(await screen.findByRole('button', { name: '改用标准脱敏' })).toBeInTheDocument()
  })
})
