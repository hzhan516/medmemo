import { beforeEach, describe, expect, it } from 'vitest'
import { render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { ModelSwitcher } from './ModelSwitcher'
import { resetWailsMock } from '@/test/mocks/wails'
import { useProviderStore } from '@/stores/providerStore'
import { useSettingsStore } from '@/stores/settingsStore'
import type { ProviderConfig } from '@/types/provider'

const provider = {
  id: 'prov_1',
  name: 'Synthetic',
  apiHost: 'https://api.example.com',
  modelId: 'model-a',
  models: [{ id: 'model-a', name: 'Model A', enabled: true }],
  enabled: true,
  group: 'test',
} as ProviderConfig

describe('ModelSwitcher selection', () => {
  beforeEach(() => {
    resetWailsMock()
    useProviderStore.setState({ providers: [provider] })
    useSettingsStore.setState({ providerHealthStatus: {} })
  })

  it('selects the first configured model when nothing is selected', async () => {
    useSettingsStore.setState({ activeProviderId: null, activeModelId: null })
    render(<ModelSwitcher />, { wrapper: MemoryRouter })
    await waitFor(() => expect(screen.getByTestId('ms-current-name')).toHaveTextContent('Model A'))
    expect(useSettingsStore.getState().activeProviderId).toBe('prov_1')
  })

  it('keeps a selection that still exists while its provider is unhealthy', () => {
    const other = { ...provider, id: 'prov_2', models: [{ id: 'model-b', name: 'Model B', enabled: true }] }
    useProviderStore.setState({ providers: [provider, other] })
    useSettingsStore.setState({
      activeProviderId: 'prov_2',
      activeModelId: 'model-b',
      providerHealthStatus: { prov_2: 'red' },
    })
    render(<ModelSwitcher />, { wrapper: MemoryRouter })
    expect(useSettingsStore.getState().activeProviderId).toBe('prov_2')
    expect(screen.getByTestId('ms-current-name')).toHaveTextContent('Model B')
  })

  it('names the configured model even when its only provider fails the health check', async () => {
    useSettingsStore.setState({
      activeProviderId: null,
      activeModelId: null,
      providerHealthStatus: { prov_1: 'red' },
    })
    render(<ModelSwitcher />, { wrapper: MemoryRouter })
    await waitFor(() => expect(screen.getByTestId('ms-current-name')).toHaveTextContent('Model A'))
  })
})
