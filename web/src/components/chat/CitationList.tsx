import { useState } from 'react'
import type { KnowledgeCitation } from '@/components/confidence/types'

interface Props {
  citations: KnowledgeCitation[] | undefined
}

const MEMORY_SOURCE = 'memory'
const WEB_ADDRESS = /^https?:\/\//i

function describeSource(citation: KnowledgeCitation): string {
  if (citation.sourceType === MEMORY_SOURCE) {
    return '个人记忆'
  }
  const chunk = citation.chunkIndex === undefined ? '' : ` · 第 ${citation.chunkIndex + 1} 段`
  return `知识库${chunk} · 相关性分数 ${citation.score.toFixed(3)}`
}

/** 回答中标注过的来源。与置信度评分无关，关闭评分时仍可查看。 */
export function CitationList({ citations }: Props) {
  const [open, setOpen] = useState(false)
  if (!citations || citations.length === 0) {
    return null
  }
  return (
    <div className="mt-2 text-xs">
      <button
        type="button"
        onClick={() => setOpen((prev) => !prev)}
        aria-expanded={open}
        className="text-muted-foreground hover:text-foreground"
      >
        参考来源（{citations.length}）
      </button>
      {open && (
        <ul className="mt-1 space-y-1">
          {citations.map((citation) => (
            <li key={`${citation.marker ?? citation.id}`} className="p-2 rounded border border-border">
              <div className="font-medium truncate" title={citation.title}>
                {citation.marker ? `[${citation.marker}] ` : ''}
                {citation.title || citation.id}
              </div>
              <div className="mt-1 text-muted-foreground line-clamp-3">{citation.snippet}</div>
              <div className="mt-1 text-muted-foreground">{describeSource(citation)}</div>
              {citation.url && WEB_ADDRESS.test(citation.url) && (
                <a href={citation.url} target="_blank" rel="noreferrer" className="text-primary hover:underline">
                  打开原文链接
                </a>
              )}
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}
