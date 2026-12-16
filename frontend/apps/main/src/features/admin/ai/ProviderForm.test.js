// @vitest-environment jsdom
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { createApp, nextTick } from 'vue'
import providerFormSource from './ProviderForm.vue?raw'
import ProviderForm from './ProviderForm.vue'
import api from '@/api'

const { emit } = vi.hoisted(() => ({ emit: vi.fn() }))
vi.mock('@/api', () => ({
  default: { getAIConfig: vi.fn(), testAIConfig: vi.fn(), updateAIConfig: vi.fn() }
}))
vi.mock('@/composables/useEmitter.js', () => ({ useEmitter: () => ({ emit }) }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key) => key }) }))

let app, host, state
const flush = async () => {
  await new Promise((resolve) => setTimeout(resolve, 25))
  for (let i = 0; i < 10; i++) {
    await Promise.resolve()
    await nextTick()
  }
}
const saved = {
  model: 'synthetic-saved',
  base_url: 'https://api.openai.com/v1',
  api_key: '••••••••••',
  has_api_key: true,
  reasoning_effort: 'synthetic-effort',
  max_tokens: 123,
  temperature: 0.3,
  vision: true
}
const mount = async (embedding = false) => {
  host = document.createElement('div')
  document.body.append(host)
  app = createApp(ProviderForm, {
    type: embedding ? 'embedding' : 'completion',
    showCompletionFields: !embedding,
    showEmbeddingFields: embedding
  })
  app.mount(host)
  state = app._instance.setupState
  await flush()
}
const submit = async () => {
  host.querySelector('form').dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
  await flush()
}
const modelInput = () => host.querySelector('input[name="model"]')
const setModel = async (value) => {
  modelInput().value = value
  modelInput().dispatchEvent(new Event('input', { bubbles: true }))
  await flush()
}
const saveButton = () => host.querySelector('button[type="submit"]')
beforeEach(() => {
  vi.clearAllMocks()
  api.getAIConfig.mockResolvedValue({ data: { data: { ...saved } } })
  api.testAIConfig.mockResolvedValue({})
  api.updateAIConfig.mockResolvedValue({})
})
afterEach(() => {
  app?.unmount()
  host?.remove()
})

test('loads the saved model and parameters without applying a preset', async () => {
  await mount()
  expect(modelInput().value).toBe('synthetic-saved')
  expect(modelInput().placeholder).toBe('admin.ai.modelPlaceholder')
  expect(state.form.values.reasoning_effort).toBe('synthetic-effort')
  expect(state.form.values.vision).toBe(true)
  state.applyPreset('openai')
  await flush()
  expect(modelInput().value).toBe('synthetic-saved')
  expect(state.form.values.api_key).toBe(saved.api_key)
  expect(api.updateAIConfig).not.toHaveBeenCalled()
})

test('completion presets have no model IDs; switching endpoints clears previous model configuration and key', async () => {
  await mount()
  for (const preset of state.presets) expect(preset).not.toHaveProperty('model')
  for (const preset of state.presets.filter((p) => p.value !== 'openai')) {
    state.form.setValues({ ...saved }, false)
    state.applyPreset(preset.value)
    await flush()
    expect(state.form.values.model).toBe('')
    expect(state.form.values.api_key).toBe('')
    expect(state.form.values.reasoning_effort).toBe('')
    expect(state.form.values.temperature).toBe('')
    expect(state.form.values.vision).toBe(false)
    expect(state.form.values.base_url).toBe(preset.base_url)
    expect(saveButton().disabled).toBe(true)
  }
  const source = providerFormSource
  const completionPresets = source
    .split('const completionPresets = [')[1]
    .split('const embeddingPresets')[0]
  expect(completionPresets).not.toMatch(/\bmodel\s*:/)
  expect(source).not.toMatch(/gpt-[0-9]|claude-sonnet|llama3\.1/)
})

test.each(['', ' \t\n '])('requires a nonblank model before test or save (%j)', async (value) => {
  await mount()
  await setModel(value)
  await state.onTest()
  await submit()
  expect(api.testAIConfig).not.toHaveBeenCalled()
  expect(api.updateAIConfig).not.toHaveBeenCalled()
  expect(host.textContent).toContain('globals.messages.required')
})

test('tests and saves the same trimmed configuration; editing invalidates the successful test', async () => {
  await mount()
  await setModel('  synthetic-new  ')
  await submit()
  expect(api.updateAIConfig).not.toHaveBeenCalled()
  await state.onTest()
  await flush()
  const tested = api.testAIConfig.mock.calls[0][1]
  expect(tested.model).toBe('synthetic-new')
  expect(tested.reasoning_effort).toBe('synthetic-effort')
  expect(modelInput().value).toBe('synthetic-new')
  expect(saveButton().disabled).toBe(false)
  await submit()
  expect(api.updateAIConfig).toHaveBeenLastCalledWith('completion', tested)
  expect(emit).toHaveBeenCalledWith(
    expect.anything(),
    expect.objectContaining({ description: 'admin.ai.completionTestSuccess' })
  )
  await setModel('synthetic-next')
  await submit()
  expect(saveButton().disabled).toBe(true)
  expect(api.updateAIConfig).toHaveBeenCalledTimes(1)
})

test('a rejected test keeps save disabled and displays the safe API error', async () => {
  await mount()
  api.testAIConfig.mockRejectedValue({
    response: { data: { message: 'Synthetic model rejected' } }
  })
  await state.onTest()
  await flush()
  await submit()
  expect(api.updateAIConfig).not.toHaveBeenCalled()
  expect(saveButton().disabled).toBe(true)
  expect(emit).toHaveBeenLastCalledWith(
    expect.anything(),
    expect.objectContaining({ variant: 'destructive', description: 'Synthetic model rejected' })
  )
})

test('failed saving retains the form and does not report success', async () => {
  await mount()
  await state.onTest()
  api.updateAIConfig.mockRejectedValue({ response: { data: { message: 'Synthetic save failed' } } })
  await submit()
  expect(modelInput().value).toBe(saved.model)
  expect(state.form.values.api_key).toBe(saved.api_key)
  expect(emit).toHaveBeenLastCalledWith(
    expect.anything(),
    expect.objectContaining({ variant: 'destructive', description: 'Synthetic save failed' })
  )
})

test('late test success never validates newer input', async () => {
  await mount()
  let finish
  api.testAIConfig.mockImplementation(
    () =>
      new Promise((resolve) => {
        finish = resolve
      })
  )
  const pending = state.onTest()
  await flush()
  await setModel('synthetic-edited-during-test')
  finish({})
  await pending
  await flush()
  await submit()
  expect(saveButton().disabled).toBe(true)
  expect(api.updateAIConfig).not.toHaveBeenCalled()
})

test('failed initial loading cannot overwrite saved configuration', async () => {
  api.getAIConfig.mockRejectedValue({ response: { data: { message: 'Synthetic load failed' } } })
  await mount()
  await setModel('synthetic-new')
  await state.onTest()
  await submit()
  expect(api.testAIConfig).not.toHaveBeenCalled()
  expect(api.updateAIConfig).not.toHaveBeenCalled()
})

test('embedding presets retain the existing model IDs and dimensions', async () => {
  await mount(true)
  expect(
    state.presets.map(({ value, model, dimensions }) => ({ value, model, dimensions }))
  ).toEqual([
    { value: 'openai-small', model: 'text-embedding-3-small', dimensions: '1536' },
    { value: 'openai-large', model: 'text-embedding-3-large', dimensions: '3072' },
    { value: 'ollama', model: 'nomic-embed-text', dimensions: '768' }
  ])
  state.applyPreset('openai-large')
  await flush()
  expect(state.form.values.model).toBe('text-embedding-3-large')
  expect(state.form.values.dimensions).toBe('3072')
  await submit()
  expect(api.updateAIConfig).toHaveBeenCalledWith(
    'embedding',
    expect.objectContaining({ model: 'text-embedding-3-large', dimensions: 3072 })
  )
})

test('manual endpoint changes clear model configuration; trailing slashes preserve the same provider', async () => {
  await mount()
  state.form.setFieldValue('base_url', saved.base_url + '/')
  await flush()
  expect(modelInput().value).toBe(saved.model)
  expect(state.form.values.api_key).toBe(saved.api_key)
  const url = host.querySelector('input[name="base_url"]')
  url.value = 'https://synthetic-provider.invalid/v1'
  url.dispatchEvent(new Event('input', { bubbles: true }))
  await flush()
  expect(modelInput().value).toBe('')
  expect(state.form.values.api_key).toBe('')
  expect(state.form.values.reasoning_effort).toBe('')
  expect(state.form.values.vision).toBe(false)
  expect(api.updateAIConfig).not.toHaveBeenCalled()
})
