import { describe, it, expect, vi } from 'vitest'
import { render, screen, waitFor } from '@/test/render'
import userEvent from '@testing-library/user-event'
import { ChatPage } from '@/pages/ChatPage'
import { setMockHandlers, EventsEmit } from '@/test/mocks/wails'
import { useChatStore } from '@/stores/chatStore'
import { SidebarItem } from '@/components/layout/SidebarItem'

interface Request {
  conversation_id: string
  ai_message_id: string
  approval_token?: string
}

const DEFAULT_TITLE = /^(新对话|New conversation)$/

function degradedStream() {
  return vi.fn(async (req: Request) => {
    if (req.approval_token) return
    EventsEmit('chat:deid:confirm', {
      conversation_id: req.conversation_id,
      ai_message_id: req.ai_message_id,
      token: 'token-1',
      destination: { provider_id: 'p', provider: 'kimi', model: 'm', endpoint: 'https://remote.example' },
      removed: ['history'],
      preview: [{ role: 'user', content: '安全预览内容' }],
    })
  })
}

async function send(text: string) {
  const user = userEvent.setup()
  render(<ChatPage />)
  await user.type(screen.getByPlaceholderText(/输入你的健康问题/), text)
  await user.keyboard('{Enter}')
  return user
}

describe('E2E: 降级发送确认', () => {
  it('shows the destination and exact preview, and a double click sends once', async () => {
    const stream = degradedStream()
    setMockHandlers({ SendMessageStream: stream })
    const user = await send('怎么办')

    await screen.findByText(/kimi \/ m（https:\/\/remote\.example）/)
    expect(screen.getByText('安全预览内容')).toBeInTheDocument()
    expect(stream).toHaveBeenCalledTimes(1)

    await user.dblClick(screen.getByRole('button', { name: '仅发送这一次' }))

    expect(stream).toHaveBeenCalledTimes(2)
    expect(stream.mock.calls[1][0]).toEqual({ ...stream.mock.calls[0][0], approval_token: 'token-1' })
  })

  it('cancel withdraws the approval and sends nothing', async () => {
    const stream = degradedStream()
    const cancel = vi.fn(async (_id: string) => {})
    setMockHandlers({ SendMessageStream: stream, CancelSendApproval: cancel })
    const user = await send('怎么办')

    await user.click(await screen.findByRole('button', { name: '取消' }))

    expect(cancel).toHaveBeenCalledTimes(1)
    expect(stream).toHaveBeenCalledTimes(1)
    expect(screen.queryByRole('button', { name: '仅发送这一次' })).not.toBeInTheDocument()
  })
})

describe('E2E: 会话标题与侧栏隐私', () => {
  it('keeps message text out of the list and its search', async () => {
    const user = await send('青霉素过敏的事')
    await waitFor(() => expect(useChatStore.getState().isStreaming).toBe(false))

    expect(screen.getByText(DEFAULT_TITLE)).toBeInTheDocument()
    expect(screen.getAllByText('青霉素过敏的事')).toHaveLength(1)

    await user.type(screen.getByPlaceholderText(/搜索/), '青霉素')
    expect(screen.queryByText(DEFAULT_TITLE)).not.toBeInTheDocument()
  })

  it('ignores a late generated title once the conversation is named', async () => {
    await send('睡不着')
    const id = useChatStore.getState().currentConversationId ?? ''

    EventsEmit('chat:title:generated', { conv_id: id, title: '睡眠问题' })
    await screen.findByText('睡眠问题')
    EventsEmit('chat:title:generated', { conv_id: id, title: '过期标题' })

    expect(screen.queryByText('过期标题')).not.toBeInTheDocument()
  })
})

describe('E2E: 手动重命名', () => {
  it('persists a typed name, even one equal to the default, but not an untouched field', async () => {
    const rename = vi.fn(async (_id: string, _title: string) => {})
    setMockHandlers({ RenameConversation: rename })
    const user = userEvent.setup()
    render(<SidebarItem id="c1" title="" />)
    const startRename = async () => {
      await user.click(screen.getAllByRole('button')[1])
      await user.click(screen.getByText('重命名'))
    }

    await startRename()
    await user.keyboard('{Enter}')
    expect(rename).not.toHaveBeenCalled()

    await startRename()
    await user.clear(screen.getByRole('textbox'))
    await user.type(screen.getByRole('textbox'), '新对话{Enter}')
    expect(rename).toHaveBeenCalledWith('c1', '新对话')
  })
})
