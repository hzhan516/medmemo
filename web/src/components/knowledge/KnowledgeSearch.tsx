import { useState, type FormEvent } from 'react'
import { Button } from '@/components/ui/button'
import { useWails } from '@/hooks/useWails'
import type { main } from '@wails/go/models'

// 后端检索式语法错误的固定标识。
const syntaxErrorMarker = 'invalid search expression'
const syntaxHelp = '支持 AND、OR、NOT（需大写）和 "短语"；词之间的空格表示 AND。'

/** 知识库的布尔与短语检索。 */
export function KnowledgeSearch() {
  const { searchKnowledge } = useWails()
  const [query, setQuery] = useState('')
  const [hits, setHits] = useState<main.KnowledgeHitDTO[] | null>(null)
  const [error, setError] = useState('')

  const search = async (event: FormEvent) => {
    event.preventDefault()
    if (!query.trim()) return
    setError('')
    try {
      setHits((await searchKnowledge(query)) ?? [])
    } catch (err) {
      setHits(null)
      const text = String(err)
      setError(text.includes(syntaxErrorMarker) ? `检索式写法有误。${syntaxHelp}` : `搜索失败：${text}`)
    }
  }

  return (
    <div className="space-y-2 text-sm">
      <form className="flex gap-2" onSubmit={search}>
        <input
          aria-label="搜索知识库"
          placeholder="搜索知识库，如：血压 NOT 运动"
          className="flex-1 rounded-md border border-border bg-background px-3 py-1.5"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
        />
        <Button type="submit" variant="outline" size="sm">搜索</Button>
      </form>
      <p className="text-xs text-gray-500">{syntaxHelp}</p>
      {error && <p className="text-red-500">{error}</p>}
      {hits?.length === 0 && <p className="text-gray-500">没有匹配的内容</p>}
      {hits && hits.length > 0 && (
        <ul className="space-y-2 rounded-md border border-border p-3">
          {hits.map((h) => (
            <li key={h.chunk_id}>
              <div className="font-medium">{h.title}</div>
              <div className="text-xs text-gray-500 dark:text-gray-400">{h.snippet}</div>
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}
