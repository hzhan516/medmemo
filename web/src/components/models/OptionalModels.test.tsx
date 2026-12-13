import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import { OptionalModels } from './OptionalModels'
import { setMockHandlers, resetWailsMock } from '@/test/mocks/wails'

const off = (id: string) => ({
  id, enabled: false, installed: false, ready: false, downloading: false,
  done_bytes: 0, total_bytes: 25 * 1024 * 1024, error: '',
})

describe('OptionalModels', () => {
  beforeEach(() => resetWailsMock())

  it('两个模型默认关闭，并显示下载大小', async () => {
    setMockHandlers({ GetOptionalModels: async () => [off('semantic'), off('reranker')] })
    render(<OptionalModels />)

    const boxes = await screen.findAllByRole('checkbox')
    expect(boxes).toHaveLength(2)
    boxes.forEach((box) => expect(box).not.toBeChecked())
    expect(screen.getAllByText(/25 MB/)).toHaveLength(2)
  })

  it('勾选后请求启用并显示下载进度', async () => {
    let enabled = false
    const setEnabled = vi.fn(async () => { enabled = true })
    setMockHandlers({
      GetOptionalModels: async () => [
        enabled ? { ...off('semantic'), enabled, downloading: true, done_bytes: 5 * 1024 * 1024 } : off('semantic'),
      ],
      SetOptionalModelEnabled: setEnabled,
    })
    render(<OptionalModels />)

    fireEvent.click(await screen.findByRole('checkbox'))

    await waitFor(() => expect(screen.getByText(/下载中 20%/)).toBeInTheDocument())
    expect(setEnabled).toHaveBeenCalledWith('semantic', true)
  })

  it('下载失败时显示原因并可重试', async () => {
    const setEnabled = vi.fn(async () => {})
    setMockHandlers({
      GetOptionalModels: async () => [{ ...off('reranker'), enabled: true, error: 'unexpected status 404' }],
      SetOptionalModelEnabled: setEnabled,
    })
    render(<OptionalModels />)

    fireEvent.click(await screen.findByRole('button', { name: '重试' }))

    expect(screen.getByText(/404/)).toBeInTheDocument()
    await waitFor(() => expect(setEnabled).toHaveBeenCalledWith('reranker', true))
  })

  it('可选择镜像站作为下载源', async () => {
    const setSource = vi.fn(async () => {})
    setMockHandlers({ GetModelDownloadSource: async () => 'https://huggingface.co', SetModelDownloadSource: setSource })
    render(<OptionalModels />)

    fireEvent.change(await screen.findByLabelText('下载源'), { target: { value: 'https://hf-mirror.com' } })

    await waitFor(() => expect(setSource).toHaveBeenCalledWith('https://hf-mirror.com'))
  })

  it('自定义地址在保存后生效，地址无效时给出提示', async () => {
    const setSource = vi.fn(async () => { throw new Error('download source must be a plain https address') })
    setMockHandlers({ GetModelDownloadSource: async () => 'https://huggingface.co', SetModelDownloadSource: setSource })
    render(<OptionalModels />)

    fireEvent.change(await screen.findByLabelText('下载源'), { target: { value: 'custom' } })
    fireEvent.change(screen.getByLabelText('镜像地址'), { target: { value: 'http://bad' } })
    expect(setSource).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole('button', { name: '保存地址' }))

    await waitFor(() => expect(screen.getByText(/请填写 https 开头的地址/)).toBeInTheDocument())
    expect(setSource).toHaveBeenCalledWith('http://bad')
  })
})
