import { useCallback, useEffect, useRef, useState } from 'react'
import { useWails } from '@/hooks/useWails'
import type { main } from '@wails/go/models'

type Job = main.ImportKnowledgeResponse

const POLL_MS = 1000

/**
 * 导入任务列表：本次提交的任务，加上启动后仍在续传的任务。
 * 只在有未完成任务时轮询；任务结束时通知调用方刷新文档列表。
 */
export function useKnowledgeImports(onSettled: () => void) {
  const { selectKnowledgeFiles, queueKnowledgeImports, listKnowledgeImports, cancelKnowledgeImport } = useWails()
  const [jobs, setJobs] = useState<Job[]>([])
  const [rejected, setRejected] = useState<Job[]>([])
  const [error, setError] = useState('')
  const watched = useRef(new Set<string>())
  const active = jobs.some((j) => j.status === 'pending')

  const refresh = useCallback(async () => {
    try {
      const all = (await listKnowledgeImports()) ?? []
      all.filter((j) => j.status === 'pending').forEach((j) => watched.current.add(j.job_id))
      setJobs(all.filter((j) => watched.current.has(j.job_id)))
      setError('')
    } catch (err) {
      console.error('Failed to list knowledge imports:', err)
      setError('无法读取导入进度')
    }
  }, [listKnowledgeImports])

  useEffect(() => {
    refresh()
  }, [refresh])

  useEffect(() => {
    if (!active) return
    const timer = setInterval(refresh, POLL_MS)
    return () => {
      clearInterval(timer)
      onSettled()
    }
  }, [active, refresh, onSettled])

  const importFiles = useCallback(async () => {
    try {
      const paths = (await selectKnowledgeFiles()) ?? []
      if (paths.length === 0) return
      const results = await queueKnowledgeImports(paths)
      results.filter((r) => r.job_id).forEach((r) => watched.current.add(r.job_id))
      setRejected(results.filter((r) => !r.job_id))
      await refresh()
      onSettled()
    } catch (err) {
      console.error('Failed to import knowledge files:', err)
      setError('导入失败')
    }
  }, [selectKnowledgeFiles, queueKnowledgeImports, refresh, onSettled])

  const cancel = useCallback(async (jobID: string) => {
    try {
      await cancelKnowledgeImport(jobID)
      await refresh()
    } catch (err) {
      console.error('Failed to cancel knowledge import:', err)
      setError('取消失败')
    }
  }, [cancelKnowledgeImport, refresh])

  return { jobs: [...rejected, ...jobs], active, error, importFiles, cancel }
}
