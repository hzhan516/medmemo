import { useCallback, useEffect, useState } from 'react'
import { Button } from '@/components/ui/button'
import { useWails } from '@/hooks/useWails'
import type { main } from '@wails/go/models'

interface Props {
  onChanged: () => void
}

/** 已删除的记忆：30 天内可恢复，也可立即永久删除。 */
export function MemoryTrash({ onChanged }: Props) {
  const { getDeletedMemories, restoreMemory, purgeMemory } = useWails()
  const [items, setItems] = useState<main.MemoryItem[]>([])
  const [error, setError] = useState('')

  const load = useCallback(async () => {
    try {
      setItems((await getDeletedMemories()) ?? [])
      setError('')
    } catch (err) {
      console.error('Failed to load deleted memories:', err)
      setError('回收站加载失败')
    }
  }, [getDeletedMemories])

  useEffect(() => {
    load()
  }, [load])

  const run = async (action: () => Promise<void>) => {
    try {
      await action()
      await load()
      onChanged()
    } catch (err) {
      console.error('Failed to change deleted memory:', err)
      setError('操作失败，请重试')
    }
  }

  return (
    <div className="p-4 text-sm">
      <p className="mb-3 text-xs text-muted-foreground">删除的记忆不会再被 AI 使用，30 天后永久擦除。</p>
      {error && <p className="mb-2 text-xs text-red-600">{error}</p>}
      {items.length === 0 && !error && <p className="text-muted-foreground">回收站是空的</p>}
      {items.map((item) => (
        <div key={item.fact_id} className="flex items-center justify-between gap-2 border-b border-border/50 py-2">
          <span>{item.subject} {item.predicate} {item.object}</span>
          <span className="flex shrink-0 gap-1">
            <Button size="sm" variant="outline" onClick={() => run(() => restoreMemory(item.fact_id))}>恢复</Button>
            <Button
              size="sm"
              variant="destructive"
              onClick={() => {
                if (confirm('永久删除后无法找回，确定吗？')) run(() => purgeMemory(item.fact_id))
              }}
            >
              永久删除
            </Button>
          </span>
        </div>
      ))}
    </div>
  )
}
