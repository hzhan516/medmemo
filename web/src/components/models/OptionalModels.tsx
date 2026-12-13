import { useCallback, useEffect, useState } from 'react'
import { Button } from '@/components/ui/button'
import { useWails } from '@/hooks/useWails'
import { DownloadSource } from './DownloadSource'
import type { main } from '@wails/go/models'

const pollIntervalMs = 1000
const bytesPerMB = 1024 * 1024

const descriptions: Record<string, { title: string; detail: string }> = {
  semantic: {
    title: '语义检索模型',
    detail: '按“意思相近”召回记忆和知识，例如问“我多重”也能找到“体重 70 公斤”。',
  },
  reranker: {
    title: '重排序模型',
    detail: '对知识库检索结果再排一次序，让最相关的资料优先给 AI 参考。回答会稍慢一点。',
  },
}

function statusText(model: main.OptionalModelStatus): string {
  if (model.downloading) {
    const percent = model.total_bytes > 0 ? Math.floor((model.done_bytes / model.total_bytes) * 100) : 0
    return percent >= 100 ? '正在加载…' : `下载中 ${percent}%`
  }
  if (model.ready) return '已启用'
  if (model.error) return `启用失败：${model.error}`
  return model.installed ? '已下载，未启用' : '未启用'
}

/** 可选本地模型开关：默认关闭，启用后在后台下载。 */
export function OptionalModels() {
  const { getOptionalModels, setOptionalModelEnabled } = useWails()
  const [models, setModels] = useState<main.OptionalModelStatus[]>([])
  const [error, setError] = useState('')

  const load = useCallback(async () => {
    try {
      setModels(await getOptionalModels())
    } catch (err) {
      console.error('Failed to load optional models:', err)
      setError('无法读取模型状态')
    }
  }, [getOptionalModels])

  const busy = models.some((m) => m.downloading)

  useEffect(() => {
    void load()
    if (!busy) return
    const timer = window.setInterval(() => void load(), pollIntervalMs)
    return () => window.clearInterval(timer)
  }, [load, busy])

  const toggle = async (id: string, enabled: boolean) => {
    setError('')
    try {
      await setOptionalModelEnabled(id, enabled)
    } catch (err) {
      console.error('Failed to change optional model:', err)
      setError('操作失败，请重试')
    }
    await load()
  }

  return (
    <div className="space-y-3 text-left">
      {models.map((model) => (
        <div key={model.id} className="space-y-1">
          <label className="flex items-start gap-2">
            <input
              type="checkbox"
              className="mt-1"
              checked={model.enabled}
              onChange={(e) => void toggle(model.id, e.target.checked)}
            />
            <span>
              <span className="text-sm font-medium text-foreground">
                {descriptions[model.id]?.title ?? model.id}
              </span>
              <span className="text-xs text-muted-foreground">（约 {Math.round(model.total_bytes / bytesPerMB)} MB）</span>
              <span className="block text-xs text-muted-foreground">{descriptions[model.id]?.detail}</span>
            </span>
          </label>
          <div className="flex items-center gap-2 pl-6 text-xs text-muted-foreground">
            <span role="status">{statusText(model)}</span>
            {model.enabled && model.error && (
              <Button size="sm" variant="outline" onClick={() => void toggle(model.id, true)}>重试</Button>
            )}
          </div>
        </div>
      ))}
      {error && <p className="text-xs text-red-600">{error}</p>}
      <DownloadSource onChanged={() => void load()} />
      <p className="text-xs text-muted-foreground">
        启用时从所选下载源获取模型文件并校验，不上传任何数据；中断后会继续下载。模型在本机运行。
      </p>
    </div>
  )
}
