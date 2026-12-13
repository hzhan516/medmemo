import { useCallback, useEffect, useState } from 'react'
import { Button } from '@/components/ui/button'
import { useWails } from '@/hooks/useWails'
import type { main } from '@wails/go/models'

interface Props {
  onChanged: () => void
}

const retentionChoices = [7, 30, 90, 365]

/** 已删除的记忆：保留期内可恢复，也可立即永久删除。 */
export function MemoryTrash({ onChanged }: Props) {
  const { getDeletedMemories, restoreMemory, purgeMemory, getMemoryTrashDays, setMemoryTrashDays } = useWails()
  const [items, setItems] = useState<main.MemoryItem[]>([])
  const [error, setError] = useState('')
  const [days, setDays] = useState(30)

  const load = useCallback(async () => {
    try {
      setDays(await getMemoryTrashDays())
      setItems((await getDeletedMemories()) ?? [])
      setError('')
    } catch (err) {
      console.error('Failed to load deleted memories:', err)
      setError('回收站加载失败')
    }
  }, [getDeletedMemories, getMemoryTrashDays])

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

  const changeDays = (next: number) => {
    if (next < days && !confirm(`超过 ${next} 天的已删除记忆、知识库快照和数据库备份会被永久删除，无法找回。确定缩短吗？`)) return
    run(() => setMemoryTrashDays(next))
  }

  return (
    <div className="p-4 text-sm">
      <div className="mb-3 flex flex-wrap items-center justify-between gap-2 text-xs text-muted-foreground">
        <p>删除的记忆不会再被 AI 读取，{days} 天后永久删除，知识库快照和升级时生成的数据库备份也按此期限删除。</p>
        <label className="flex items-center gap-1">
          保留时间
          <select
            className="rounded-md border border-border bg-background px-2 py-1"
            value={days}
            onChange={(e) => changeDays(Number(e.target.value))}
          >
            {[...new Set([...retentionChoices, days])].sort((a, b) => a - b).map((d) => (
              <option key={d} value={d}>{d} 天</option>
            ))}
          </select>
        </label>
      </div>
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
