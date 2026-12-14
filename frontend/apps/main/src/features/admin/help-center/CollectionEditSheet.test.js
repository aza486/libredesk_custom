// @vitest-environment jsdom
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { createApp, h, nextTick, reactive } from 'vue'
import CollectionEditSheet from './CollectionEditSheet.vue'

const state = vi.hoisted(() => ({ getCollections: vi.fn(), emit: vi.fn() }))
vi.mock('@/api', () => ({ default: { getCollections: state.getCollections } }))
vi.mock('@/composables/useEmitter.js', () => ({ useEmitter: () => ({ emit: state.emit }) }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key) => key }) }))
vi.mock('@shared-ui/components/ui/sheet', async () => {
  const { h } = await import('vue')
  return {
    Sheet: {
      props: ['open'],
      setup:
        (props, { slots }) =>
        () =>
          props.open ? h('section', slots.default?.()) : null
    },
    SheetContent: {
      setup:
        (_, { slots }) =>
        () =>
          h('div', slots.default?.())
    },
    SheetTitle: 'h2',
    SheetDescription: 'p'
  }
})
vi.mock('@shared-ui/components/ui/form/index.js', async () => {
  const { Field } = await import('vee-validate')
  return { FormField: Field, FormControl: 'div', FormItem: 'div', FormMessage: 'span' }
})
vi.mock('@shared-ui/components/ui/input', async () => {
  const { h } = await import('vue')
  return {
    Input: {
      props: ['modelValue'],
      emits: ['update:modelValue'],
      setup:
        (props, { emit, attrs }) =>
        () =>
          h('input', {
            ...attrs,
            value: props.modelValue,
            onInput: (event) => emit('update:modelValue', event.target.value)
          })
    }
  }
})
vi.mock('@shared-ui/components/ui/textarea', async () => {
  const { h } = await import('vue')
  return {
    Textarea: {
      props: ['modelValue'],
      emits: ['update:modelValue'],
      setup:
        (props, { emit, attrs }) =>
        () =>
          h('textarea', {
            ...attrs,
            value: props.modelValue,
            onInput: (event) => emit('update:modelValue', event.target.value)
          })
    }
  }
})
vi.mock('@shared-ui/components/ui/button', () => ({ Button: 'button' }))
vi.mock('@shared-ui/components/ui/badge', () => ({ Badge: 'span' }))
vi.mock('@shared-ui/components/ui/select', () => ({
  Select: 'div',
  SelectContent: 'div',
  SelectItem: 'span',
  SelectTrigger: 'button',
  SelectValue: 'span'
}))
vi.mock('@shared-ui/components/SwitchField.vue', () => ({ default: 'div' }))
vi.mock('./IconPicker.vue', () => ({ default: 'div' }))

let app, root, props, submit, pending
const flush = async () => {
  for (let i = 0; i < 12; i++) await nextTick()
}
const collection = (id, name) => ({
  id,
  name,
  locale: 'en',
  parent_id: 0,
  created_at: '2026-01-01T00:00:00Z',
  updated_at: '2026-01-01T00:00:00Z'
})
const mount = async (isOpen = false) => {
  props.isOpen = isOpen
  app = createApp({ render: () => h(CollectionEditSheet, props) })
  app.config.globalProperties.$t = (key) => key
  app.mount(root)
  await flush()
}
const open = async (record) => {
  props.collection = record
  props.isOpen = true
  await flush()
}
const resolveParents = async (index = 0) => {
  pending[index].resolve({ data: { data: [] } })
  await flush()
}
const nameInput = () => root.querySelector('input[name="name"]')
const editName = async (name) => {
  const input = nameInput()
  expect(input.matches(':disabled')).toBe(false)
  input.value = name
  input.dispatchEvent(new Event('input', { bubbles: true }))
  await flush()
}
const clickUpdate = async () => {
  const button = [...root.querySelectorAll('button')].find(
    (item) => item.textContent === 'globals.messages.update'
  )
  button.click()
  await flush()
}

beforeEach(() => {
  pending = []
  state.emit.mockReset()
  state.getCollections
    .mockReset()
    .mockImplementation(() => new Promise((resolve, reject) => pending.push({ resolve, reject })))
  submit = vi.fn()
  props = reactive({
    isOpen: false,
    helpCenterId: 7,
    collection: collection(11, 'Original synthetic name'),
    submitForm: submit
  })
  root = document.createElement('div')
  document.body.appendChild(root)
})
afterEach(() => {
  app?.unmount()
  root.remove()
  vi.restoreAllMocks()
})

test('blocks editing and submitting until initialization, then persists exactly the edited name', async () => {
  await mount()
  await open(props.collection)
  expect(root.querySelector('fieldset').getAttribute('aria-busy')).toBe('true')
  expect(nameInput().matches(':disabled')).toBe(true)
  await clickUpdate()
  expect(submit).not.toHaveBeenCalled()
  await resolveParents()
  expect(nameInput().value).toBe('Original synthetic name')
  expect(root.querySelector('fieldset').getAttribute('aria-busy')).toBe('false')
  await editName('')
  expect(nameInput().value).toBe('')
  await editName('Replacement synthetic name')
  await clickUpdate()
  await vi.waitFor(() => expect(submit).toHaveBeenCalledTimes(1))
  expect(submit.mock.calls[0][0].name).toBe('Replacement synthetic name')
})

test('ignores a stale response after closing and reopening with a different collection', async () => {
  await mount()
  await open(props.collection)
  props.isOpen = false
  await flush()
  await open(collection(12, 'Second collection'))
  await resolveParents(1)
  await editName('Edited second collection')
  const focus = vi.spyOn(HTMLElement.prototype, 'focus')
  await resolveParents(0)
  expect(nameInput().value).toBe('Edited second collection')
  expect(focus).not.toHaveBeenCalled()
  expect(root.querySelector('fieldset').getAttribute('aria-busy')).toBe('false')
})

test('initializes a sheet mounted already open without a declaration-order failure', async () => {
  await mount(true)
  expect(pending).toHaveLength(1)
  await resolveParents()
  expect(nameInput().value).toBe('Original synthetic name')
  expect(nameInput().matches(':disabled')).toBe(false)
})

test('a rejected parent request reports the existing error and completes initialization', async () => {
  await mount(true)
  pending[0].reject(new Error('Synthetic parent request failure'))
  await flush()
  expect(state.emit).toHaveBeenCalledTimes(1)
  expect(nameInput().matches(':disabled')).toBe(false)
  expect(nameInput().value).toBe('Original synthetic name')
})

test('unmounting during a parent request prevents stale errors and focus changes', async () => {
  await mount(true)
  app.unmount()
  app = undefined
  const focus = vi.spyOn(HTMLElement.prototype, 'focus')
  pending[0].reject(new Error('Synthetic stale request failure'))
  await flush()
  expect(state.emit).not.toHaveBeenCalled()
  expect(focus).not.toHaveBeenCalled()
})
