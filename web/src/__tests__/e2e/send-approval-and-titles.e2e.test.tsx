import { describe, it, expect, vi } from 'vitest'
import { render, screen } from '@/test/render'
import userEvent from '@testing-library/user-event'
import { ChatPage } from '@/pages/ChatPage'
import { setMockHandlers, EventsEmit } from '@/test/mocks/wails'

interface Request {
  conversation_id: string
  ai_message_id: string
  approval_token?: string
}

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
