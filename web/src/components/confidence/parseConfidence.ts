import { parseBreakdown, type ConfidenceLevel, type ConfidenceResult, type KnowledgeCitation } from './types'

// 合法置信度等级集合，用于数据校验
const validConfidenceLevels: Set<ConfidenceLevel> = new Set(['A', 'B', 'C', 'D', 'E'])

function normalizeConfidenceLevel(level: unknown): ConfidenceLevel {
  return level && validConfidenceLevels.has(level as ConfidenceLevel) ? (level as ConfidenceLevel) : 'E'
}

function parseCitations(raw: unknown): KnowledgeCitation[] | undefined {
  if (!Array.isArray(raw)) {
    return undefined
  }
  const citations = raw
    .map((item) => {
      const record = item as Record<string, unknown>
      return {
        id: String(record.id ?? ''),
        title: String(record.title ?? ''),
        source: String(record.source ?? ''),
        url: record.url ? String(record.url) : undefined,
        snippet: String(record.snippet ?? ''),
        score: Number(record.score ?? 0),
        marker: record.marker ? Number(record.marker) : undefined,
        sourceType: record.source_type ? String(record.source_type) : undefined,
        chunkIndex: record.source_type === 'knowledge' ? Number(record.chunk_index ?? 0) : undefined,
      }
    })
    .filter((c) => c.id || c.title)
  return citations.length > 0 ? citations : undefined
}

/** 实时事件、切换会话和启动加载共用同一份解析，避免某条路径漏字段。 */
export function parseConfidence(value: unknown): ConfidenceResult | undefined {
  if (!value) {
    return undefined
  }
  const raw = value as Record<string, unknown>
  return {
    overallScore: (raw.overall_score as number) ?? 0,
    level: normalizeConfidenceLevel(raw.level),
    breakdown: parseBreakdown(raw.breakdown),
    explanation: (raw.explanation as string) ?? '',
    suggestion: (raw.suggestion as string) ?? '',
    missingInfo: (raw.missing_info as string[]) ?? [],
    citations: parseCitations(raw.citations),
  }
}
