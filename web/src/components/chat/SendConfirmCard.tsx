import { useState } from 'react'
import { Button } from '@/components/ui/button'
import type { PendingSend } from '@/hooks/useFactConfirmation'

interface Props {
  send: PendingSend
  onSend: () => Promise<void>
  onCancel: () => Promise<void>
}

const REMOVED_LABELS: Record<string, string> = {
  history: '无法完成检查的历史消息',
  context: '无法完成检查的记忆与资料片段',
}

const ROLE_LABELS: Record<string, string> = { system: '系统说明', user: '你', assistant: '助手' }

/**
 * 严格脱敏无法检查全部内容时，展示实际会发出的完整内容，由本人决定只发这一次或取消。
 */
export function SendConfirmCard({ send, onSend, onCancel }: Props) {
  const [busy, setBusy] = useState(false)
  const { destination } = send

  return (
    <section
      aria-label="确认发送内容"
      className="shrink-0 mx-4 mb-2 rounded-lg border border-border bg-muted/50 p-3 text-sm"
    >
      <p className="font-medium">部分内容无法完成脱敏检查，尚未发送任何内容</p>
      <p className="mt-1">
        发送目标：{destination.provider} / {destination.model}（{destination.endpoint}）
      </p>
      <p>已移除：{send.removed.map((r) => REMOVED_LABELS[r] ?? r).join('、')}</p>
      <ul
        aria-label="发送预览"
        tabIndex={0}
        className="mt-2 max-h-48 overflow-y-auto rounded-md border border-border bg-background p-2 text-xs"
      >
        {send.preview.map((message, index) => (
          <li key={index} className="whitespace-pre-wrap break-words">
            <span className="font-medium">{ROLE_LABELS[message.role] ?? message.role}：</span>
            {message.content}
          </li>
        ))}
      </ul>
      <div className="mt-2 flex gap-2">
        <Button
          size="sm"
          disabled={busy}
          onClick={() => {
            setBusy(true)
            void onSend()
          }}
        >
          仅发送这一次
        </Button>
        <Button size="sm" variant="outline" onClick={() => void onCancel()}>
          取消
        </Button>
      </div>
    </section>
  )
}
