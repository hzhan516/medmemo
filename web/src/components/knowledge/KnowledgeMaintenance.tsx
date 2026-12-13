import { useCallback, useEffect, useState } from 'react'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { useWails } from '@/hooks/useWails'
import type { main } from '@wails/go/models'

interface Props {
  onChanged: () => void
}

/** 知识库导出、历史版本和索引重建。 */
export function KnowledgeMaintenance({ onChanged }: Props) {
  const wails = useWails()
  const { listKnowledgeSnapshots } = wails
  const [snapshots, setSnapshots] = useState<main.KnowledgeSnapshotDTO[]>([])
  const [note, setNote] = useState('')
  const [confirming, setConfirming] = useState('')
  const [busy, setBusy] = useState(false)
  const [message, setMessage] = useState('')

  const reload = useCallback(async () => {
    try {
      setSnapshots((await listKnowledgeSnapshots()) ?? [])
    } catch (err) {
      setMessage(`操作失败：${String(err)}`)
    }
  }, [listKnowledgeSnapshots])

  useEffect(() => {
    reload()
  }, [reload])

  const run = async (action: () => Promise<string>) => {
    setBusy(true)
    setConfirming('')
    setMessage('正在处理…')
    try {
      setMessage(await action())
      await reload()
    } catch (err) {
      setMessage(`操作失败：${String(err)}`)
    } finally {
      setBusy(false)
    }
  }

  const exportJSON = () => run(async () => {
    const path = await wails.exportKnowledge()
    return path ? `已导出到 ${path}` : ''
  })
  const rebuild = () => run(async () => `索引已重建，共 ${await wails.rebuildKnowledgeIndex()} 个片段`)
  const save = () => run(async () => {
    await wails.createKnowledgeSnapshot(note.trim())
    setNote('')
    return '已保存快照'
  })
  const restore = (id: string) => run(async () => {
    await wails.restoreKnowledgeSnapshot(id)
    onChanged()
    return '已恢复到所选快照'
  })
  const remove = (id: string) => run(async () => {
    await wails.deleteKnowledgeSnapshot(id)
    return '已删除快照'
  })

  return (
    <Card>
      <CardContent className="p-4 pt-4 space-y-3 text-sm">
        <div className="flex flex-wrap items-center gap-2">
          <Button variant="outline" size="sm" disabled={busy} onClick={exportJSON}>导出 JSON</Button>
          <Button variant="outline" size="sm" disabled={busy} onClick={rebuild}>重建索引</Button>
          <input
            aria-label="快照备注"
            placeholder="快照备注（可选）"
            className="rounded-md border border-border bg-background px-2 py-1"
            value={note}
            onChange={(e) => setNote(e.target.value)}
          />
          <Button variant="outline" size="sm" disabled={busy} onClick={save}>保存快照</Button>
        </div>
        <p className="text-xs text-gray-500">
          导出文件不加密，请妥善保管。快照保存当时的全部文档：之后删除文档，快照里仍然保留，删除快照才会清除。
        </p>
        {message && <p role="status">{message}</p>}
        {snapshots.length > 0 && (
          <ul className="space-y-1">
            {snapshots.map((s) => (
              <li key={s.id} className="flex items-center justify-between gap-2">
                <span className="truncate">
                  {new Date(s.created_at).toLocaleString()} · {s.documents} 篇{s.note && ` · ${s.note}`}
                </span>
                <span className="flex shrink-0 gap-1">
                  {confirming === s.id ? (
                    <Button size="sm" disabled={busy} onClick={() => restore(s.id)}>确认恢复</Button>
                  ) : (
                    <Button variant="ghost" size="sm" disabled={busy} onClick={() => setConfirming(s.id)}>恢复</Button>
                  )}
                  <Button variant="ghost" size="sm" disabled={busy} onClick={() => remove(s.id)}>删除快照</Button>
                </span>
              </li>
            ))}
          </ul>
        )}
      </CardContent>
    </Card>
  )
}
