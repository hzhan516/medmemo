import { useEffect, useState } from 'react'
import { useWails } from '@/hooks/useWails'

// 上限与后端一致：注入记忆不超过 3 条。
const choices = [1, 2, 3]

/** 每次对话带入多少条记忆。 */
export function MemoryRecallSetting() {
  const { getMemoryRecallLimit, setMemoryRecallLimit } = useWails()
  const [limit, setLimit] = useState(3)
  const [error, setError] = useState('')

  useEffect(() => {
    getMemoryRecallLimit()
      .then((n) => { if (n) setLimit(n) })
      .catch((err) => setError(`读取设置失败：${String(err)}`))
  }, [getMemoryRecallLimit])

  const change = async (next: number) => {
    setError('')
    try {
      await setMemoryRecallLimit(next)
      setLimit(next)
    } catch (err) {
      setError(`保存失败：${String(err)}`)
    }
  }

  return (
    <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
      <label className="flex items-center gap-1">
        每次带入记忆
        <select
          className="rounded-md border border-border bg-background px-2 py-1"
          value={limit}
          onChange={(e) => change(Number(e.target.value))}
        >
          {choices.map((n) => <option key={n} value={n}>{n} 条</option>)}
        </select>
      </label>
      <span>过敏记录始终带上，不计入条数。</span>
      {error && <span role="alert" className="text-red-600">{error}</span>}
    </div>
  )
}
