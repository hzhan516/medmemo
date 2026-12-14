import { useState } from 'react'
import { Button } from '@/components/ui/button'
import type { FactChoice, PendingFact } from '@/hooks/useFactConfirmation'

interface FactConfirmCardProps {
  fact: PendingFact
  remaining: number
  onResolve: (factId: string, choice: FactChoice, value?: string, date?: string) => Promise<void>
  onCancel: () => void
}

function localToday(): string {
  const now = new Date()
  return new Date(now.getTime() - now.getTimezoneOffset() * 60_000).toISOString().slice(0, 10)
}

/**
 * 回答依赖一条可能过时的记录时，请本人选择：仍大致如此、更新数据或本次不用。
 */
export function FactConfirmCard({ fact, remaining, onResolve, onCancel }: FactConfirmCardProps) {
  const [editing, setEditing] = useState(false)
  const [value, setValue] = useState('')
  const [date, setDate] = useState(localToday)
  const [busy, setBusy] = useState(false)

  const resolve = async (choice: FactChoice) => {
    setBusy(true)
    await onResolve(fact.fact_id, choice, value.trim(), date)
    setBusy(false)
  }

  return (
    <section
      aria-label="核实记录"
      className="shrink-0 mx-4 mb-2 rounded-lg border border-border bg-muted/50 p-3 text-sm"
    >
      <p className="font-medium">回答前请核实这条记录（剩余 {remaining} 条）</p>
      <p className="mt-1">对象：本人。记录内容：{fact.label}</p>
      <p className="text-xs text-muted-foreground">
        测量日期：{fact.observed_date || '未知'}；录入日期：{fact.recorded_date}；来源：你此前确认的记录
      </p>
      {editing && (
        <div className="mt-2 flex flex-wrap items-center gap-2">
          <input
            aria-label="最新数值"
            placeholder="最新数值（含单位）"
            value={value}
            onChange={(e) => setValue(e.target.value)}
            className="rounded-md border border-border bg-background px-2 py-1"
          />
          <input
            aria-label="测量日期"
            type="date"
            value={date}
            max={localToday()}
            onChange={(e) => setDate(e.target.value)}
            className="rounded-md border border-border bg-background px-2 py-1"
          />
          <Button size="sm" disabled={busy || !value.trim() || !date} onClick={() => resolve('update')}>
            保存新数据
          </Button>
        </div>
      )}
      <div className="mt-2 flex flex-wrap gap-2">
        <Button size="sm" variant="outline" disabled={busy} onClick={() => resolve('confirm')}>
          仍大致如此
        </Button>
        <Button size="sm" variant="outline" disabled={busy} onClick={() => setEditing(true)}>
          更新数据
        </Button>
        <Button size="sm" variant="outline" disabled={busy} onClick={() => resolve('skip')}>
          本次不用
        </Button>
        <Button size="sm" variant="ghost" disabled={busy} onClick={onCancel}>
          取消提问
        </Button>
      </div>
    </section>
  )
}
