import { useEffect, useState } from 'react'
import { useWails } from '@/hooks/useWails'
import type { main } from '@wails/go/models'

interface Props {
  item: main.MemoryItem
}

/** 记忆的来源原话与修改记录。 */
export function MemoryTrail({ item }: Props) {
  const { getMemorySources, getMemoryHistory } = useWails()
  const [sources, setSources] = useState<main.MemorySource[]>([])
  const [history, setHistory] = useState<main.MemoryVersion[]>([])
  const [error, setError] = useState('')

  useEffect(() => {
    let stale = false
    Promise.all([getMemorySources(item.fact_id), getMemoryHistory(item.fact_id)])
      .then(([s, h]) => {
        if (stale) return
        setSources(s ?? [])
        setHistory(h ?? [])
      })
      .catch((err: unknown) => {
        console.error('Failed to load memory trail:', err)
        if (!stale) setError('来源和修改记录加载失败')
      })
    return () => { stale = true }
  }, [item, getMemorySources, getMemoryHistory])

  if (error) return <p className="mt-3 text-xs text-red-600">{error}</p>

  return (
    <div className="mt-3 space-y-3 border-t border-border pt-3 text-xs">
      <div>
        <div className="mb-1 font-medium">来源原话</div>
        {sources.length === 0 && <p className="text-muted-foreground">没有可显示的来源（对话已删除，或记录早于来源追溯）。</p>}
        {sources.map((s) => (
          <p key={`${s.conversation_id}-${s.said_at}`} className="text-muted-foreground">{s.content}</p>
        ))}
      </div>
      {history.length > 0 && (
        <div>
          <div className="mb-1 font-medium">修改记录</div>
          {history.map((v) => (
            <p key={v.replaced_at} className="text-muted-foreground">
              {new Date(v.replaced_at).toLocaleString('zh-CN')} 前：{v.subject} {v.predicate} {v.object}
            </p>
          ))}
        </div>
      )}
    </div>
  )
}
