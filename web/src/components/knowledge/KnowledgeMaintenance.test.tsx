import { describe, it, expect, beforeEach } from 'vitest'
import { render, screen } from '@/test/render'
import userEvent from '@testing-library/user-event'
import { KnowledgeMaintenance } from './KnowledgeMaintenance'
import { resetWailsMock, setMockHandlers } from '@/test/mocks/wails'

const snapshot = { id: 's1', note: '第一版', documents: 3, created_at: 1_760_000_000_000 }

describe('KnowledgeMaintenance', () => {
  beforeEach(() => resetWailsMock())

  it('says when snapshots are deleted', async () => {
    setMockHandlers({ GetMemoryTrashDays: async () => 7 })
    render(<KnowledgeMaintenance onChanged={() => {}} />)

    expect(await screen.findByText(/快照 7 天后自动删除/)).toBeInTheDocument()
  })

  it('restores a snapshot only after a second click and then reports the change', async () => {
    const restored: unknown[] = []
    let changed = 0
    setMockHandlers({
      ListKnowledgeSnapshots: async () => [snapshot],
      RestoreKnowledgeSnapshot: async (id: unknown) => { restored.push(id) },
    })
    render(<KnowledgeMaintenance onChanged={() => { changed++ }} />)

    await userEvent.click(await screen.findByRole('button', { name: '恢复' }))
    expect(restored).toEqual([])
    await userEvent.click(screen.getByRole('button', { name: '确认恢复' }))

    expect(await screen.findByText('已恢复到所选快照')).toBeInTheDocument()
    expect(restored).toEqual(['s1'])
    expect(changed).toBe(1)
  })

  it('saves a snapshot with its note, and reports rebuild results and failures', async () => {
    const notes: unknown[] = []
    setMockHandlers({
      CreateKnowledgeSnapshot: async (note: unknown) => { notes.push(note); return snapshot },
      RebuildKnowledgeIndex: async () => 12,
      ExportKnowledge: async () => { throw new Error('磁盘已满') },
    })
    render(<KnowledgeMaintenance onChanged={() => {}} />)

    await userEvent.type(screen.getByLabelText('快照备注'), '整理前')
    await userEvent.click(screen.getByRole('button', { name: '保存快照' }))
    expect(await screen.findByText('已保存快照')).toBeInTheDocument()
    expect(notes).toEqual(['整理前'])

    await userEvent.click(screen.getByRole('button', { name: '重建索引' }))
    expect(await screen.findByText('索引已重建，共 12 个片段')).toBeInTheDocument()

    await userEvent.click(screen.getByRole('button', { name: '导出 JSON' }))
    expect(await screen.findByText(/操作失败.*磁盘已满/)).toBeInTheDocument()
  })
})
