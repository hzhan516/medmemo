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
    const offDeid = EventsOn('chat:deid:confirm', (p: { conversation_id: string }) => {
      stopWaiting(p.conversation_id, '脱敏失败，已拦截发送，内容未发往云端')
    })
    return () => {
      offFacts()
      offDeid()
    }
  }, [stopWaiting])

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

  const pendingFacts = (conversationId && pending[conversationId]?.facts) || []
  return { pendingFacts, rememberRequest, resolveFact, cancelFactConfirmation }
}
