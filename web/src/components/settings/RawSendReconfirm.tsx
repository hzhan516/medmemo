import { RawSendWarningDialog } from '@/components/settings/RawSendWarningDialog'
import { useSettingsStore } from '@/stores/settingsStore'

/** 级别已是关闭但从未确认过风险时补问一次（升级前的设置、配置文件或环境变量） */
export function RawSendReconfirm() {
  const due = useSettingsStore((s) => s.desensitizationLevel === 'off' && !s.rawSendAcknowledged)
  const setLevel = useSettingsStore((s) => s.setDesensitizationLevel)

  return (
    <RawSendWarningDialog
      open={due}
      cancelLabel="改用标准脱敏"
      // 保存失败时 store 已回滚并记录日志，弹窗保持打开即可
      onCancel={() => { void setLevel('standard').catch(() => {}) }}
      onConfirm={() => { void setLevel('off').catch(() => {}) }}
    />
  )
}
