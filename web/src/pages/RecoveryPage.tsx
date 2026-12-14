import { useCallback, useEffect, useState } from 'react'
import { Button } from '@/components/ui/button'
import type { RecoveryApi, RecoverySnapshot, RecoveryStatus, RollbackPlan } from '@/lib/recoveryApi'

interface Props {
  api: RecoveryApi
}

const formatTime = (value: string) => new Date(value).toLocaleString('zh-CN')

/**
 * 离线恢复：应用没有打开数据库时运行。回退前展示影响，本人确认后才替换。
 */
export function RecoveryPage({ api }: Props) {
  const [status, setStatus] = useState<RecoveryStatus | null>(null)
  const [plan, setPlan] = useState<RollbackPlan | null>(null)
  const [done, setDone] = useState<RollbackPlan | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  const run = useCallback(async (action: () => Promise<void>) => {
    setBusy(true)
    setError('')
    try {
      await action()
    } catch (e) {
      setError(String(e))
    }
    setBusy(false)
  }, [])

  useEffect(() => {
    void run(async () => setStatus(await api.GetRecoveryStatus()))
  }, [api, run])

  const prepare = (snapshot: RecoverySnapshot) =>
    run(async () => setPlan(await api.PrepareRollback(snapshot.name)))

  const confirm = (current: RollbackPlan) =>
    run(async () => {
      setPlan(null)
      await api.ConfirmRollback(current.token)
      setDone(current)
    })

  const cancel = () =>
    run(async () => {
      setPlan(null)
      await api.CancelRollback()
    })

  const rolledBack = done !== null || status?.rolled_back === true

  return (
    <main className="mx-auto max-w-2xl p-6 text-sm space-y-4">
      <h1 className="text-lg font-semibold">离线恢复</h1>
      {status?.startup_error && (
        <p role="alert" className="rounded-md border border-destructive p-3">
          应用未能正常启动：{status.startup_error}
        </p>
      )}
      {status?.notice && <p role="status">{status.notice}</p>}
      {error && (
        <p role="alert" className="rounded-md border border-destructive p-3 break-words">
          {error}。当前数据库保持原样。
        </p>
      )}
      {status && <p className="text-muted-foreground break-all">数据目录：{status.data_dir}</p>}

      {rolledBack ? (
        <section aria-label="回退完成" className="space-y-2">
          <p className="font-medium">数据库已回退到升级前的版本。</p>
          {done && (
            <p className="break-all">
              回退前的数据保存在 {done.preserved_path}，保留到 {formatTime(done.retain_until)}。
            </p>
          )}
          <p>找回办法：关闭所有版本的应用，移走 medmemo.db 及其 -journal、-wal、-shm 文件，把保全副本复制为 medmemo.db，删除 recovery/rolled-back.json，再启动当前版本。</p>
          <p>请改用与该版本匹配的旧版应用（{done?.reader ?? '见版本说明'}），或主动选择重新升级。</p>
          <div className="flex gap-2">
            <Button size="sm" disabled={busy} onClick={() => run(() => api.QuitRecovery())}>
              退出
            </Button>
            <Button size="sm" variant="outline" disabled={busy} onClick={() => run(() => api.UpgradeAgain())}>
              重新升级
            </Button>
          </div>
        </section>
      ) : (
        <>
          <section aria-label="升级前快照" className="space-y-2">
            <h2 className="font-medium">升级前快照</h2>
            {status && !status.snapshots?.length && <p>没有可用的快照。</p>}
            <ul className="space-y-2">
              {status?.snapshots?.map((snapshot) => (
                <li key={snapshot.name} className="rounded-md border border-border p-3">
                  <p className="break-all">{snapshot.name}</p>
                  {snapshot.trusted && (
                    <p className="text-muted-foreground">
                      {formatTime(snapshot.created_at)}，结构版本 {snapshot.schema}，由 {snapshot.created_by} 在升级前生成
                    </p>
                  )}
                  {snapshot.problem && <p className="text-destructive break-words">不可用：{snapshot.problem}</p>}
                  <Button
                    size="sm"
                    disabled={busy || !snapshot.trusted || Boolean(snapshot.problem)}
                    onClick={() => prepare(snapshot)}
                  >
                    校验并查看影响
                  </Button>
                </li>
              ))}
            </ul>
          </section>

          {plan && (
            <section aria-label="确认回退" className="rounded-md border border-border bg-muted/50 p-3 space-y-1">
              <p className="font-medium">旧版本 {plan.reader} 已读回快照中的记录。确认后才会替换。</p>
              <p>快照时间：{formatTime(plan.snapshot_time)}</p>
              <p>
                回退后不再出现：{plan.lost_conversations} 个会话、{plan.lost_messages} 条消息、
                {plan.lost_facts} 条记忆。不会自动合并。
              </p>
              <p>快照之后新增的知识库文档、模型服务商和其他记录在旧库中同样不存在，可在保全副本中找回。</p>
              <p className="break-all">
                当前数据会另存到 {plan.preserved_path}，保留到 {formatTime(plan.retain_until)}。
              </p>
              <div className="flex gap-2">
                <Button size="sm" disabled={busy} onClick={() => confirm(plan)}>
                  确认回退
                </Button>
                <Button size="sm" variant="outline" disabled={busy} onClick={cancel}>
                  取消
                </Button>
              </div>
            </section>
          )}

          {!status?.startup_error && (
            <Button size="sm" variant="outline" disabled={busy} onClick={() => run(() => api.LeaveRecovery())}>
              不回退，退出恢复
            </Button>
          )}
        </>
      )}

      {Boolean(status?.preserved?.length) && (
        <section aria-label="保全副本">
          <h2 className="font-medium">已保全的副本</h2>
          <ul>
            {status?.preserved?.map((path) => (
              <li key={path} className="break-all">
                {path}
              </li>
            ))}
          </ul>
        </section>
      )}
    </main>
  )
}
