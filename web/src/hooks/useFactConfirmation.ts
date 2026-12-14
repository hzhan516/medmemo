import { useCallback, useEffect, useRef, useState } from 'react'
import { EventsOn } from '@wails/runtime/runtime'
import { logger } from '@/lib/logger'
import { useChatStore } from '@/stores/chatStore'
import { useWails } from './useWails'

export interface PendingFact {
  fact_id: string
  label: string
  observed_date: string
  recorded_date: string
}

export type FactChoice = 'confirm' | 'update' | 'skip'

type SendRequest = Parameters<ReturnType<typeof useWails>['sendMessageStream']>[0]

/** 严格脱敏降级后，后端等待本人确认的一次性发送。 */
export interface PendingSend {
  ai_message_id: string
  token: string
  destination: { provider_id: string; provider: string; model: string; endpoint: string }
  removed: string[]
  preview: { role: string; content: string }[]
}

interface Pending {
  aiMessageId: string
  facts: PendingFact[]
}

/**
 * 发送前的数据核实：后端要求核实时暂停本次提问，全部处理完后原样重发。
 * 按会话分别保存，避免一个会话的待办覆盖另一个。
 */
export function useFactConfirmation(
  conversationId: string | null,
  setError: (message: string) => void
) {
  const wails = useWails()
  const [pending, setPending] = useState<Record<string, Pending>>({})
  const requests = useRef(new Map<string, SendRequest>())
  const [sends, setSends] = useState<Record<string, PendingSend>>({})

  const stopWaiting = useCallback((convId: string, reason: string) => {
    const store = useChatStore.getState()
    store.setLastMessageErrorForConversation(convId, reason)
    store.setStreamingForConversation(convId, false)
  }, [])

  useEffect(() => {
    const offFacts = EventsOn(
      'chat:fact:confirm',
      (p: { conversation_id: string; ai_message_id: string; facts: PendingFact[] }) => {
        setPending((all) => ({
          ...all,
          [p.conversation_id]: { aiMessageId: p.ai_message_id, facts: p.facts },
        }))
      }
    )
    const offDeid = EventsOn('chat:deid:confirm', (p: PendingSend & { conversation_id: string }) => {
      setSends((all) => ({ ...all, [p.conversation_id]: p }))
    })
    return () => {
      offFacts()
      offDeid()
    }
  }, [])

  const rememberRequest = useCallback((request: SendRequest) => {
    requests.current.set(request.ai_message_id, request)
  }, [])

  const drop = useCallback((convId: string) => {
    setPending((all) => {
      const { [convId]: _removed, ...rest } = all
      return rest
    })
  }, [])

  const resolveFact = useCallback(
    async (factId: string, choice: FactChoice, value = '', observedDate = '') => {
      const current = conversationId ? pending[conversationId] : undefined
      if (!conversationId || !current) return
      try {
        await wails.resolveFactConfirmation({
          conversation_id: conversationId,
          fact_id: factId,
          choice,
          value,
          observed_date: observedDate,
        })
        const facts = current.facts.filter((f) => f.fact_id !== factId)
        if (facts.length > 0) {
          setPending((all) => ({ ...all, [conversationId]: { ...current, facts } }))
          return
        }
        drop(conversationId)
        const request = requests.current.get(current.aiMessageId)
        if (request) await wails.sendMessageStream(request)
      } catch (e) {
        logger.error('处理数据核实失败:', e)
        setError(String(e))
      }
    },
    [conversationId, pending, wails, drop, setError]
  )

  const cancelFactConfirmation = useCallback(() => {
    if (!conversationId) return
    drop(conversationId)
    stopWaiting(conversationId, '已取消本次发送')
  }, [conversationId, drop, stopWaiting])

  const takeSend = useCallback(
    (convId: string) => {
      const current = sends[convId]
      setSends((all) => {
        const { [convId]: _removed, ...rest } = all
        return rest
      })
      return current
    },
    [sends]
  )

  const approveSend = useCallback(async () => {
    if (!conversationId) return
    const current = takeSend(conversationId)
    const request = current && requests.current.get(current.ai_message_id)
    if (!current || !request) return
    try {
      await wails.sendMessageStream({ ...request, approval_token: current.token } as SendRequest)
    } catch (e) {
      logger.error('确认发送失败:', e)
      stopWaiting(conversationId, String(e))
      setError(String(e))
    }
  }, [conversationId, takeSend, wails, stopWaiting, setError])

  const cancelSend = useCallback(async () => {
    if (!conversationId || !takeSend(conversationId)) return
    stopWaiting(conversationId, '已取消本次发送，内容未发往云端')
    try {
      await wails.cancelSendApproval(conversationId)
    } catch (e) {
      logger.error('取消发送失败:', e)
    }
  }, [conversationId, takeSend, wails, stopWaiting])

  const pendingFacts = (conversationId && pending[conversationId]?.facts) || []
  const pendingSend = conversationId ? sends[conversationId] : undefined
  return {
    pendingFacts,
    rememberRequest,
    resolveFact,
    cancelFactConfirmation,
    pendingSend,
    approveSend,
    cancelSend,
  }
}
