export const factTypes: { value: string; label: string }[] = [
  { value: 'measurement', label: '测量值' },
  { value: 'condition', label: '疾病' },
  { value: 'medication', label: '用药' },
  { value: 'allergy', label: '过敏' },
  { value: 'symptom', label: '症状' },
  { value: 'other', label: '其他' },
]

export function factTypeLabel(value: string): string {
  return factTypes.find((t) => t.value === value)?.label ?? '未分类'
}
