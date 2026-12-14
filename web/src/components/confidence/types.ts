/**
 * 回答置信度机制类型定义（前端）。
 * 与后端 entity.ConfidenceResult 对应。
 */

export type ConfidenceLevel = 'A' | 'B' | 'C' | 'D' | 'E'

export interface ConfidenceBreakdown {
  knowledge_source: number
  reasoning: number
  context: number
  // 仅旧版记录带有：当时的评分包含用户反馈
  history?: number
  uncertainty: number
}

// 只带回实际记录过的维度，缺失的不能补成 0。
export function parseBreakdown(raw: unknown): ConfidenceBreakdown {
  const values = (raw ?? {}) as Partial<ConfidenceBreakdown>
  return {
    knowledge_source: values.knowledge_source ?? 0,
    reasoning: values.reasoning ?? 0,
    context: values.context ?? 0,
    uncertainty: values.uncertainty ?? 0,
    ...(values.history === undefined ? {} : { history: values.history }),
  }
}

export interface KnowledgeCitation {
  id: string
  title: string
  source: string
  url?: string
  snippet: string
  score: number
  marker?: number
  sourceType?: string
  chunkIndex?: number
}

export interface ConfidenceResult {
  overallScore: number
  level: ConfidenceLevel
  breakdown: ConfidenceBreakdown
  explanation: string
  suggestion: string
  missingInfo: string[]
  citations?: KnowledgeCitation[]
}

export type ConfidenceBarMode = 'expanded' | 'compact' | 'hidden'

export const levelConfig: Record<ConfidenceLevel, {
  color: string
  label: string
  icon: string
}> = {
  A: { color: '#27ae60', label: '高度确信', icon: '✅' },
  B: { color: '#3498db', label: '较为确信', icon: '👍' },
  C: { color: '#f39c12', label: '中等确信', icon: '⚠️' },
  D: { color: '#e67e22', label: '低确信', icon: '❗' },
  E: { color: '#e74c3c', label: '不确定', icon: '🚫' },
}

export const levelSuggestion: Record<ConfidenceLevel, string> = {
  A: '可作为参考',
  B: '建议与医生讨论',
  C: '仅供参考，强烈建议咨询医生',
  D: '信息有限，建议咨询医生',
  E: '信息不足，无法评估，请咨询医生',
}

export const dimensionLabels: Record<keyof ConfidenceBreakdown, string> = {
  knowledge_source: '知识来源可靠性',
  reasoning: '推理链完整性',
  context: '上下文完整度',
  history: '历史反馈（旧版记录）',
  uncertainty: '不确定性表达',
}
