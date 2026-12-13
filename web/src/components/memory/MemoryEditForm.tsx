import { useState } from 'react'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import type { main } from '@wails/go/models'
import { factTypes } from './factTypes'

interface Props {
  item: main.MemoryItem
  onSave: (edit: main.MemoryEdit) => Promise<void>
  onCancel: () => void
}

const textFields = [
  { key: 'subject', label: '主语' },
  { key: 'predicate', label: '谓语' },
  { key: 'object', label: '宾语' },
] as const

export function MemoryEditForm({ item, onSave, onCancel }: Props) {
  const [edit, setEdit] = useState<main.MemoryEdit>({
    subject: item.subject,
    predicate: item.predicate,
    object: item.object,
    confidence: item.confidence,
    fact_type: item.fact_type,
  })

  return (
    <form
      className="space-y-2 text-sm"
      onSubmit={(e) => {
        e.preventDefault()
        onSave(edit)
      }}
    >
      {textFields.map((field) => (
        <label key={field.key} className="flex items-center gap-2">
          <span className="w-14 shrink-0 text-muted-foreground">{field.label}</span>
          <Input required value={edit[field.key]} onChange={(e) => setEdit({ ...edit, [field.key]: e.target.value })} />
        </label>
      ))}
      <label className="flex items-center gap-2">
        <span className="w-14 shrink-0 text-muted-foreground">可信度</span>
        <Input
          type="number" min={0} max={100} required
          value={Math.round(edit.confidence * 100)}
          onChange={(e) => setEdit({ ...edit, confidence: Number(e.target.value) / 100 })}
        />
      </label>
      <label className="flex items-center gap-2">
        <span className="w-14 shrink-0 text-muted-foreground">类别</span>
        <select
          className="h-9 flex-1 rounded-md border border-border bg-background px-2"
          value={edit.fact_type}
          onChange={(e) => setEdit({ ...edit, fact_type: e.target.value })}
        >
          <option value="">未分类</option>
          {factTypes.map((t) => <option key={t.value} value={t.value}>{t.label}</option>)}
        </select>
      </label>
      <div className="flex justify-end gap-2 pt-2">
        <Button type="button" size="sm" variant="outline" onClick={onCancel}>取消</Button>
        <Button type="submit" size="sm">保存</Button>
      </div>
    </form>
  )
}
