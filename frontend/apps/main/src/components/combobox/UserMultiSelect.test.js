// @vitest-environment jsdom
import { afterEach, expect, test, vi } from 'vitest'
import { createApp, h, ref, nextTick } from 'vue'
import UserMultiSelect from './UserMultiSelect.vue'
const state = vi.hoisted(() => ({ props: null, select: null, all: null }))
vi.mock('./SelectCombobox.vue', () => ({
  default: {
    props: ['items', 'allowAll', 'allSelected'],
    emits: ['select', 'select-all'],
    setup(props, { emit }) {
      state.props = props
      state.select = (user) => emit('select', user)
      state.all = () => emit('select-all')
      return () => h('div')
    }
  }
}))
let app, host
afterEach(() => {
  app?.unmount()
  host?.remove()
})
const employees = Array.from({ length: 30 }, (_, i) => ({
  value: String(i + 1),
  label: `Employee ${i + 1}`,
  type: 'agent',
  enabled: true
}))
async function mount(props = {}) {
  const model = ref([employees[0]])
  const updates = vi.fn((value) => {
    model.value = value
  })
  app = createApp({
    render: () =>
      h(UserMultiSelect, {
        items: employees,
        allowAll: true,
        modelValue: model.value,
        'onUpdate:modelValue': updates,
        ...props
      })
  })
  host = document.createElement('div')
  document.body.append(host)
  app.mount(host)
  await nextTick()
  return { model, updates }
}
test('one bulk change adds the complete eligible scope once, computes selected state, and allows removal', async () => {
  const extra = [
    { value: '31', label: 'Disabled', type: 'agent', enabled: false },
    { value: '32', label: 'AI', type: 'ai_assistant', enabled: true },
    { value: '33', label: 'Contact', type: 'contact', enabled: true }
  ]
  const { model, updates } = await mount({ items: [...employees, ...extra] })
  state.all()
  await nextTick()
  expect(model.value).toHaveLength(30)
  expect(updates).toHaveBeenCalledTimes(1)
  expect(updates.mock.calls[0][1]).toEqual({ bulk: true })
  expect(new Set(model.value.map((u) => u.value)).size).toBe(30)
  expect(state.props.allSelected).toBe(true)
  state.all()
  expect(updates).toHaveBeenCalledTimes(1)
  host.querySelector('[aria-label="Employee 2 entfernen"]').click()
  await nextTick()
  expect(model.value).toHaveLength(29)
  expect(state.props.allSelected).toBe(false)
  state.select(employees[1])
  await nextTick()
  expect(state.props.allSelected).toBe(true)
})
test('uses the server scope independently of regular list and keeps preselected identities', async () => {
  const { model } = await mount({ items: employees.slice(0, 2), allItems: employees })
  state.all()
  await nextTick()
  expect(model.value).toHaveLength(30)
})
test('leaves unrelated owner and visibility selections without the batch action', async () => {
  await mount({ allowAll: false })
  expect(state.props.allowAll).toBe(false)
})
