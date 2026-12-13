import { useEffect, useState } from 'react'
import { Button } from '@/components/ui/button'
import { useWails } from '@/hooks/useWails'

const officialSource = 'https://huggingface.co'
const presets = [
  { value: officialSource, label: '官方（huggingface.co）' },
  { value: 'https://hf-mirror.com', label: '镜像站（hf-mirror.com，第三方）' },
]
const customChoice = 'custom'

interface Props {
  onChanged: () => void
}

/** 可选模型的下载源：官方、预置镜像或自定义地址。文件由哈希校验，换源不影响完整性。 */
export function DownloadSource({ onChanged }: Props) {
  const { getModelDownloadSource, setModelDownloadSource } = useWails()
  const [choice, setChoice] = useState(officialSource)
  const [custom, setCustom] = useState('')
  const [error, setError] = useState('')

  useEffect(() => {
    getModelDownloadSource()
      .then((source) => {
        if (!source) return
        const preset = presets.some((p) => p.value === source)
        setChoice(preset ? source : customChoice)
        setCustom(preset ? '' : source)
      })
      .catch((err) => console.error('Failed to read model download source:', err))
  }, [getModelDownloadSource])

  const save = async (source: string) => {
    setError('')
    try {
      await setModelDownloadSource(source)
      onChanged()
    } catch (err) {
      console.error('Failed to change model download source:', err)
      setError('保存失败，请填写 https 开头的地址')
    }
  }

  const select = (value: string) => {
    setChoice(value)
    if (value !== customChoice) void save(value)
  }

  return (
    <div className="space-y-2 text-xs">
      <label className="flex items-center gap-2 text-muted-foreground">
        下载源
        <select
          className="rounded-md border border-border bg-background px-2 py-1"
          value={choice}
          onChange={(e) => select(e.target.value)}
        >
          {presets.map((p) => <option key={p.value} value={p.value}>{p.label}</option>)}
          <option value={customChoice}>自定义地址</option>
        </select>
      </label>
      {choice === customChoice && (
        <div className="flex gap-2">
          <input
            aria-label="镜像地址"
            className="min-w-0 flex-1 rounded-md border border-border bg-background px-2 py-1"
            placeholder="https://"
            value={custom}
            onChange={(e) => setCustom(e.target.value)}
          />
          <Button size="sm" variant="outline" onClick={() => void save(custom)}>保存地址</Button>
        </div>
      )}
      {error && <p className="text-red-600">{error}</p>}
    </div>
  )
}
