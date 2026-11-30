import { computed, ref, watch, onScopeDispose } from 'vue'
import { defineStore } from 'pinia'
import { useUserStore } from './user'
import api from '../api'
import { handleHTTPError } from '@shared-ui/utils/http.js'
import { useEmitter } from '../composables/useEmitter'
import { EMITTER_EVENTS } from '../constants/emitterEvents'

export const useEmployeeFavoritesStore = defineStore('employeeFavorites', () => {
  const account = useUserStore()
  const emitter = useEmitter()
  const confirmed = ref([])
  const pending = ref(new Map())
  const ready = ref(false)
  let generation = 0
  let intentSequence = 0
  let chain = Promise.resolve()
  const favoriteAgents = computed(() => {
    const result = new Set(confirmed.value)
    for (const [id, { selected }] of pending.value) {
      if (selected) result.add(id)
      else result.delete(id)
    }
    return [...result]
  })
  const report = (error) => emitter.emit(EMITTER_EVENTS.SHOW_TOAST, {
    variant: 'destructive', description: handleHTTPError(error).message
  })
  // Serialize reads and writes so late refreshes cannot replace newer writes.
  const enqueue = (fn) => {
    const task = chain.then(fn)
    chain = task.catch(() => {})
    return task
  }
  const refresh = () => {
    const epoch = generation
    return enqueue(async () => {
      if (!account.userID || epoch !== generation) return
      try {
        const response = await api.getEmployeeFavorites()
        if (epoch !== generation) return
        confirmed.value = response.data.data.map(String)
        ready.value = true
      } catch (error) {
        if (epoch === generation) {
          ready.value = false
          report(error)
        }
      }
    })
  }
  watch(() => account.userID, () => {
    generation++
    confirmed.value = []
    pending.value = new Map()
    ready.value = false
    void refresh()
  }, { immediate: true, flush: 'sync' })

  const toggleFavorite = (value) => {
    if (!ready.value || !account.userID) return
    const id = String(value)
    const selected = !favoriteAgents.value.includes(id)
    const epoch = generation
    const token = ++intentSequence
    const intent = { selected, token }
    pending.value.set(id, intent)
    return enqueue(async () => {
      if (epoch !== generation) return
      try {
        const response = await api.setEmployeeFavorite(id, selected)
        if (epoch === generation) confirmed.value = response.data.data.map(String)
      } catch (error) {
        if (epoch === generation) {
          report(error)
          // A timeout may follow a committed write. Re-read the authoritative DB.
          try {
            const response = await api.getEmployeeFavorites()
            if (epoch === generation) confirmed.value = response.data.data.map(String)
          } catch {
            if (epoch === generation) { confirmed.value = []; ready.value = false }
          }
        }
      } finally {
        if (epoch === generation && pending.value.get(id)?.token === token) pending.value.delete(id)
      }
    })
  }
  const sync = () => { if (document.visibilityState !== 'hidden') void refresh() }
  window.addEventListener('focus', sync)
  document.addEventListener('visibilitychange', sync)
  const timer = setInterval(sync, 15000)
  onScopeDispose(() => {
    clearInterval(timer)
    window.removeEventListener('focus', sync)
    document.removeEventListener('visibilitychange', sync)
  })
  // The legacy global "favoriteAgents" key has no owner. Never read/import/delete it.
  return { favoriteAgents, ready, refresh, toggleFavorite }
})
