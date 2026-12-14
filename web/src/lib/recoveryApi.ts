/** 离线恢复窗口的后端绑定。正常模式下不存在。 */
export interface RecoverySnapshot {
  name: string
  trusted: boolean
  schema: number
  created_at: string
  created_by: string
  reader: string
  problem: string
}

export interface RecoveryStatus {
  snapshots: RecoverySnapshot[] | null
  rolled_back: boolean
  notice: string
  preserved: string[] | null
  startup_error: string
  data_dir: string
}

export interface RollbackPlan {
  token: string
  snapshot: string
  snapshot_time: string
  schema: number
  reader: string
  lost_conversations: number
  lost_messages: number
  lost_facts: number
  preserved_path: string
  retain_until: string
}

export interface RecoveryApi {
  GetRecoveryStatus: () => Promise<RecoveryStatus>
  PrepareRollback: (snapshot: string) => Promise<RollbackPlan>
  ConfirmRollback: (token: string) => Promise<void>
  CancelRollback: () => Promise<void>
  LeaveRecovery: () => Promise<void>
  UpgradeAgain: () => Promise<void>
  QuitRecovery: () => Promise<void>
}

export function recoveryApi(): RecoveryApi | undefined {
  const bound = window as unknown as { go?: { main?: { RecoveryApp?: RecoveryApi } } }
  return bound.go?.main?.RecoveryApp
}
