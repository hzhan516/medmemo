import { useEffect, useRef } from 'react'
import { AlertTriangle } from 'lucide-react'
import { useSettingsStore } from '@/stores/settingsStore'

interface Props {
  open: boolean
  cancelLabel?: string
  onCancel: () => void
  onConfirm: () => void
}

/** 关闭脱敏前的风险确认；只有这里的确认按钮会记录“已确认” */
export function RawSendWarningDialog({ open, cancelLabel = '取消', onCancel, onConfirm }: Props) {
  const ref = useRef<HTMLDialogElement>(null)
  // 原生模态框：盖住其他弹层，并让背后界面无法聚焦
  const show = () => {
    if (ref.current && !ref.current.open) ref.current.showModal()
  }
  useEffect(show, [open])

  if (!open) return null

  return (
    <dialog
      ref={ref}
      className="w-full max-w-sm rounded-xl border border-destructive/40 bg-background p-5 shadow-xl backdrop:bg-black/50"
      role="alertdialog"
      aria-labelledby="raw-send-title"
      onCancel={(event) => {
        event.preventDefault()
        onCancel()
      }}
      // 连按 Escape 时浏览器会强制关闭，未作选择就重新弹出
      onClose={show}
    >
      <div className="space-y-4">
        <h2 id="raw-send-title" className="flex items-center gap-2 text-base font-semibold text-destructive">
          <AlertTriangle className="w-5 h-5 shrink-0" />
          关闭脱敏（高危）
        </h2>
        <div className="space-y-2 text-sm text-foreground">
          <p>关闭后，你输入的内容、历史对话和健康记忆会以原文发送给所选模型，包括云端服务商。</p>
          <p>姓名、手机号、证件号等不会被遮盖，发出后无法撤回。标题生成、对话压缩和记忆提取同样发送原文。</p>
        </div>
        <div className="flex justify-end gap-2">
          <button
            onClick={onCancel}
            className="px-4 py-2 rounded-lg border border-border text-sm font-medium text-foreground hover:bg-accent transition-colors"
          >
            {cancelLabel}
          </button>
          <button
            onClick={() => {
              useSettingsStore.getState().acknowledgeRawSend()
              onConfirm()
            }}
            className="px-4 py-2 rounded-lg bg-destructive text-destructive-foreground text-sm font-medium hover:bg-destructive/90 transition-colors"
          >
            我了解风险，仍要关闭
          </button>
        </div>
      </div>
    </dialog>
  )
}
