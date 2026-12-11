// @vitest-environment jsdom
import { beforeEach, afterEach, test, expect, vi } from 'vitest'
import { reactive, nextTick } from 'vue'
import { createPinia, setActivePinia, disposePinia } from 'pinia'
import { useEmployeeFavoritesStore } from './employeeFavorites'

const mocks = vi.hoisted(() => ({
  account: null,
  api: { getEmployeeFavorites: vi.fn(), setEmployeeFavorite: vi.fn() },
  emit: vi.fn()
}))
vi.mock('./user', () => ({ useUserStore: () => mocks.account }))
vi.mock('../api', () => ({ default: mocks.api }))
vi.mock('../composables/useEmitter', () => ({ useEmitter: () => ({ emit: mocks.emit }) }))

// Vitest aliases window to the Node global, whose localStorage may be undefined.
// Use its actual jsdom window (with Vitest's non-opaque localhost origin).
const legacyStorage = () => globalThis.jsdom.window.localStorage
let pinia, database
const response = () => ({ data: { data: [...database] } })
const flush = async () => {
  for (let i = 0; i < 30; i++) {
    await Promise.resolve()
    await nextTick()
  }
}

beforeEach(() => {
  // Keep the fixture visible to normal browser-style accesses as well.
  vi.stubGlobal('localStorage', legacyStorage())
  expect(window.localStorage).toBe(legacyStorage())
  legacyStorage().clear()
  vi.useFakeTimers()
  vi.clearAllMocks()
  mocks.account = reactive({ userID: 101 })
  database = new Set()
  mocks.api.getEmployeeFavorites.mockImplementation(async () => response())
  mocks.api.setEmployeeFavorite.mockImplementation(async (id, selected) => {
    if (selected) database.add(id)
    else database.delete(id)
    return response()
  })
  pinia = createPinia()
  setActivePinia(pinia)
})
afterEach(() => {
  try {
    disposePinia(pinia)
    legacyStorage().clear()
  } finally {
    vi.useRealTimers()
    vi.unstubAllGlobals()
  }
})

test('add/remove, rapid repeated clicks and server reload', async () => {
  const store = useEmployeeFavoritesStore()
  await flush()
  store.toggleFavorite('102')
  store.toggleFavorite('102')
  store.toggleFavorite('102')
  await flush()
  expect([...database]).toEqual(['102'])
  expect(store.favoriteAgents).toEqual(['102'])
  disposePinia(pinia)
  pinia = createPinia()
  setActivePinia(pinia)
  const reloaded = useEmployeeFavoritesStore()
  await flush()
  expect(reloaded.favoriteAgents).toEqual(['102'])
  await reloaded.toggleFavorite('102')
  expect(reloaded.favoriteAgents).toEqual([])
})
test(
  'other browser/device updates refresh on focus and polling without full-list overwrite',
  async () => {
    const store = useEmployeeFavoritesStore()
    await flush()
    database.add('103')
    window.dispatchEvent(new Event('focus'))
    await flush()
    expect(store.favoriteAgents).toEqual(['103'])
    await store.toggleFavorite('102')
    expect([...database]).toEqual(['103', '102'])
    database.delete('103')
    await vi.advanceTimersByTimeAsync(15000)
    expect(store.favoriteAgents).toEqual(['102'])
  }
)
test('ownerless legacy data never migrates, even after removing a server favorite', async () => {
  legacyStorage().setItem('favoriteAgents', '["102"]')
  const store = useEmployeeFavoritesStore()
  await flush()
  expect(store.favoriteAgents).toEqual([])
  expect(mocks.api.setEmployeeFavorite).not.toHaveBeenCalled()
  await store.toggleFavorite('102')
  await store.toggleFavorite('102')
  await store.refresh()
  expect(store.favoriteAgents).toEqual([])
  expect(legacyStorage().getItem('favoriteAgents')).toBe('["102"]')
})
test('failed write rolls back and timeout after commit reconciles from server', async () => {
  const store = useEmployeeFavoritesStore()
  await flush()
  mocks.api.setEmployeeFavorite.mockRejectedValueOnce(new Error('offline'))
  await store.toggleFavorite('102')
  expect(store.favoriteAgents).toEqual([])
  mocks.api.setEmployeeFavorite.mockImplementationOnce(async () => {
    database.add('102')
    throw new Error('timeout')
  })
  await store.toggleFavorite('102')
  expect(store.favoriteAgents).toEqual(['102'])
  expect(mocks.emit).toHaveBeenCalledTimes(2)
})
test('failed reconciliation clears unconfirmed state; later refresh recovers', async () => {
  const store = useEmployeeFavoritesStore()
  await flush()
  mocks.api.setEmployeeFavorite.mockRejectedValueOnce(new Error('offline'))
  mocks.api.getEmployeeFavorites.mockRejectedValueOnce(new Error('offline'))
  await store.toggleFavorite('102')
  expect(store.ready).toBe(false)
  expect(store.favoriteAgents).toEqual([])
  await store.refresh()
  expect(store.ready).toBe(true)
})
test('account switch clears favorites immediately and ignores old responses', async () => {
  const store = useEmployeeFavoritesStore()
  await flush()
  let resolve
  mocks.api.setEmployeeFavorite.mockImplementationOnce(() => {
    return new Promise((r) => {
      resolve = r
    })
  })
  const write = store.toggleFavorite('102')
  await flush()
  mocks.account.userID = null
  expect(store.favoriteAgents).toEqual([])
  resolve({ data: { data: ['102'] } })
  await write
  mocks.account.userID = 104
  await flush()
  expect(store.favoriteAgents).toEqual([])
})
