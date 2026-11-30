// @vitest-environment jsdom
import { afterEach, expect, test, vi } from 'vitest'
import { createApp, h, reactive, nextTick, toRef } from 'vue'
import SelectCombobox from './SelectCombobox.vue'
const mocks = vi.hoisted(() => ({ favorites: null }))
vi.mock('@/stores/employeeFavorites', () => ({ useEmployeeFavoritesStore: () => mocks.favorites }))
vi.mock('@/stores/user', () => ({ useUserStore: () => ({ userID: 99 }) }))
vi.mock('pinia', () => ({ storeToRefs: (store) => ({ favoriteAgents: toRef(store, 'favoriteAgents') }) }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: x => x }) }))
vi.mock('@shared-ui/components/ui/combobox/ComboBox.vue', () => ({ default: {
  props: ['items'], setup: (props, { slots }) => () => h('div', props.items.map(item => h('div', { 'data-id': item.value }, slots.item({ item }))))
} }))
let app, host
afterEach(() => { app?.unmount(); host?.remove() })
test('existing stars, favorite-first alphabetical order and none-last remain intact', async () => {
  const toggle = vi.fn()
  mocks.favorites = reactive({ favoriteAgents: ['2'], toggleFavorite: toggle })
  const items = [{value:'none',label:'None'}, {value:'1',label:'Anna'}, {value:'3',label:'Berta'}, {value:'2',label:'Zoe'}]
  app = createApp({ render: () => h(SelectCombobox, { type: 'user', items }) })
  host = document.createElement('div'); document.body.append(host); app.mount(host); await nextTick()
  expect([...host.querySelectorAll('[data-id]')].map(x => x.dataset.id)).toEqual(['2','1','3','none'])
  expect([...host.querySelectorAll('button')].map(x => x.textContent.trim())).toEqual(['★','☆','☆'])
  host.querySelector('button').click(); expect(toggle).toHaveBeenCalledWith('2')
})
