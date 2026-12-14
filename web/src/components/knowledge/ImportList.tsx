import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import type { main } from '@wails/go/models'

interface Props {
  jobs: main.ImportKnowledgeResponse[]
  onCancel: (jobID: string) => void
}

const statusText: Record<string, string> = {
  pending: '导入中',
  indexed: '已完成',
  indexed_vector_unavailable: '已完成（仅关键词检索）',
  error: '失败',
  cancelled: '已取消',
}

export function ImportList({ jobs, onCancel }: Props) {
  if (jobs.length === 0) return null
  return (
    <Card>
      <CardContent className="p-4 text-sm space-y-3">
        <div className="font-medium">导入任务</div>
        {jobs.map((job) => {
          const percent = job.total > 0 ? Math.round((job.processed / job.total) * 100) : 0
          return (
            <div key={job.job_id || job.file_name} className="space-y-1">
              <div className="flex items-center justify-between gap-2">
                <span className="truncate">{job.file_name}</span>
                <span className="shrink-0 text-gray-500 dark:text-gray-400">
                  <span>{statusText[job.status] ?? job.status}</span>
                  {job.status === 'pending' && job.total > 0 && <span> · {percent}%（{job.processed}/{job.total}）</span>}
                </span>
              </div>
              {job.status === 'pending' && (
                <div className="flex items-center gap-2">
                  <progress className="h-1.5 flex-1" max={100} value={percent} aria-label={`${job.file_name} 进度`} />
                  <Button size="sm" variant="ghost" onClick={() => onCancel(job.job_id)}>取消导入</Button>
                </div>
              )}
              {job.error && <div className="text-xs text-red-500">{job.error}</div>}
            </div>
          )
        })}
      </CardContent>
    </Card>
  )
}
