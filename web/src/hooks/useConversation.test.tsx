import { describe, it, expect, vi, beforeEach } from 'vitest'
import { renderHook, waitFor, act } from '@testing-library/react'
import { useConversation } from './useConversation'
import { setMockHandlers, resetWailsMock, EventsEmit } from '@/test/mocks/wails'
import { useProviderStore } from '@/stores/providerStore'
import { useSettingsStore } from '@/stores/settingsStore'
import type { ProviderConfig } from '@/types/provider'

describe('useConversation', () => {
  beforeEach(() => {
    resetWailsMock()
    setMockHandlers({})

    const provider: ProviderConfig = {
      id: 'prov_1',
      templateId: 'kimi',
      name: 'Kimi Test',
      apiHost: 'https://api.example.com',
      apiKey: 'test-key',
      modelId: 'kimi-lite',
      models: [{ id: 'kimi-lite', name: 'Kimi Lite', enabled: true }],
      authMethod: 'api_key',
      authParams: {},
      enabled: true,
      group: 'test',
      sortOrder: 0,
      createdAt: Date.now(),
      updatedAt: Date.now(),
      needsApiKey: false,
    }

    useProviderStore.setState({ providers: [provider] })
    useSettingsStore.setState({
      activeProviderId: 'prov_1',
      activeModelId: 'kimi-lite',
      providerHealthStatus: { prov_1: 'green' },
    })
  })

  it('sendMessage passes ai_message_id matching the local assistant message', async () => {
    let capturedRequest: Record<string, unknown> | null = null
    setMockHandlers({
      CreateConversation: vi.fn(() => Promise.resolve('conv_test_1')),
      CheckEmergency: vi.fn(() => Promise.resolve({ level: 'none', message: '', action: '' })),
      SendMessageStream: vi.fn((req: Record<string, unknown>) => {
        capturedRequest = req
        return Promise.resolve()
      }),
    })

    const { result } = renderHook(() => useConversation())

    await act(async () => {
      await result.current.sendMessage('你好')
    })

    await waitFor(() => {
      expect(capturedRequest).not.toBeNull()
    })

    expect(capturedRequest).toHaveProperty('ai_message_id')
    expect(typeof capturedRequest!.ai_message_id).toBe('string')
    expect((capturedRequest!.ai_message_id as string).length).toBeGreaterThan(0)

    const messages = result.current.messages
    const assistantMsg = messages.find((m) => m.role === 'assistant')
    expect(assistantMsg).toBeDefined()
    expect(assistantMsg!.id).toBe(capturedRequest!.ai_message_id)
  })

  it('waits for every stale record before sending the question', async () => {
    const send = vi.fn(() => Promise.resolve())
    const resolve = vi.fn(() => Promise.resolve())
    setMockHandlers({
      CreateConversation: vi.fn(() => Promise.resolve('conv_fact')),
      CheckEmergency: vi.fn(() => Promise.resolve({ level: 'none', message: '', action: '' })),
      SendMessageStream: send,
      ResolveFactConfirmation: resolve,
    })
    const { result } = renderHook(() => useConversation())
    await act(async () => {
      await result.current.sendMessage('我现在多重')
    })
    const request = (send.mock.calls[0] as unknown[])[0] as { ai_message_id: string }
    act(() => {
      EventsEmit('chat:fact:confirm', {
        conversation_id: 'conv_fact',
        ai_message_id: request.ai_message_id,
        facts: ['a', 'b'].map((id) => ({
          fact_id: id,
          label: '体重是 110公斤',
          observed_date: '',
          recorded_date: '2026-09-01',
        })),
      })
    })

    await act(async () => {
      await result.current.resolveFact('a', 'skip')
    })
    expect(send).toHaveBeenCalledTimes(1)
    expect(result.current.pendingFacts).toHaveLength(1)

    await act(async () => {
      await result.current.resolveFact('b', 'confirm')
    })
    expect(resolve).toHaveBeenCalledTimes(2)
    expect(send).toHaveBeenCalledTimes(2)
    expect((send.mock.calls[1] as unknown[])[0]).toEqual(request)
    expect(result.current.pendingFacts).toHaveLength(0)
    expect(result.current.messages.filter((m) => m.role === 'user')).toHaveLength(1)
  })

  it('cancelling releases the input without sending', async () => {
    const send = vi.fn(() => Promise.resolve())
    setMockHandlers({
      CreateConversation: vi.fn(() => Promise.resolve('conv_cancel')),
      CheckEmergency: vi.fn(() => Promise.resolve({ level: 'none', message: '', action: '' })),
      SendMessageStream: send,
    })
    const { result } = renderHook(() => useConversation())
    await act(async () => {
      await result.current.sendMessage('我现在多重')
    })
    act(() => {
      EventsEmit('chat:fact:confirm', {
        conversation_id: 'conv_cancel',
        ai_message_id: 'unused',
        facts: [{ fact_id: 'a', label: 'x', observed_date: '', recorded_date: '2026-09-01' }],
      })
    })
    act(() => result.current.cancelFactConfirmation())
    expect(result.current.pendingFacts).toHaveLength(0)
    expect(result.current.isStreaming).toBe(false)
    expect(send).toHaveBeenCalledTimes(1)
  })
})
