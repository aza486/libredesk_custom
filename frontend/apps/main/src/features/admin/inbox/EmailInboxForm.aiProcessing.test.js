// @vitest-environment jsdom
import { afterEach, expect, test, vi } from 'vitest'
import { createApp, defineComponent, h, nextTick } from 'vue'
import EmailInboxForm from './EmailInboxForm.vue'

vi.mock('@/api', () => ({ default: { getInboxSignatures: vi.fn().mockResolvedValue({ data: { data: [] } }) } }))
vi.mock('@/composables/useEmitter', () => ({ useEmitter: () => ({ emit: vi.fn() }) }))
vi.mock('@main/stores/users', () => ({ useUsersStore: () => ({ users: [], fetchUsers: vi.fn() }) }))
vi.mock('@/stores/appSettings', () => ({ useAppSettingsStore: () => ({ settings: {} }) }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: key => key }) }))
vi.mock('@main/components/combobox/UserMultiSelect.vue', () => ({ default: defineComponent({ setup: () => () => h('div') }) }))
vi.mock('@main/components/combobox/SelectCombobox.vue', () => ({ default: defineComponent({ setup: () => () => h('div') }) }))
let app, host
const flush = async () => {
  await new Promise(resolve => setTimeout(resolve, 30))
  for (let i = 0; i < 15; i++) { await Promise.resolve(); await nextTick() }
}
afterEach(() => { app?.unmount(); host?.remove() })
const values = {
  name: 'Private inbox', from: 'private@example.test', owner_user_ids: [101, 102],
  imap: { host: 'imap.example.test', port: 993, mailbox: 'INBOX', username: 'test', password: 'secret', tls_type: 'tls', read_interval: '5m', scan_inbox_since: '48h' },
  smtp: { host: 'smtp.example.test', port: 587, username: 'test', password: 'secret', max_conns: 10, max_msg_retries: 3, idle_timeout: '25s', pool_wait_timeout: '120s', auth_protocol: 'login', tls_type: 'starttls' }
}
const aiSwitch = () => [...host.querySelectorAll('p')]
  .find(el => el.textContent === 'admin.inbox.aiProcessing')?.parentElement.querySelector('[role="switch"]')

test.each(['password', 'oauth2'])('loads and saves false/true with shared owners for %s', async authType => {
  const submit = vi.fn()
  host = document.createElement('div'); document.body.append(host)
  app = createApp(EmailInboxForm, {
    initialValues: { ...values, access_mode: 'personal', ai_processing_enabled: false, auth_type: authType, config: { auth_type: authType }, oauth: authType === 'oauth2' ? { provider: 'google' } : undefined },
    submitForm: submit
  })
  app.config.globalProperties.$t = key => key
  app.mount(host); await flush()
  expect(aiSwitch().getAttribute('aria-checked')).toBe('false')
  const save = async () => {
    host.querySelector('form').dispatchEvent(new Event('submit', { cancelable: true, bubbles: true }))
    await flush()
  }
  await save()
  expect(submit).toHaveBeenLastCalledWith(expect.objectContaining({ ai_processing_enabled: false, owner_user_ids: [101, 102] }))
  aiSwitch().click(); await flush(); await save()
  expect(submit).toHaveBeenLastCalledWith(expect.objectContaining({ ai_processing_enabled: true, owner_user_ids: [101, 102] }))
})

test.each(['public', 'personal'])('default enabled, visible only for personal (%s)', async mode => {
  host = document.createElement('div'); document.body.append(host)
  app = createApp(EmailInboxForm, { initialValues: { ...values, auth_type: 'password', access_mode: mode }, submitForm: vi.fn(), isNewForm: true })
  app.config.globalProperties.$t = key => key
  app.mount(host); await flush()
  if (mode === 'public') expect(aiSwitch()).toBeUndefined()
  else expect(aiSwitch().getAttribute('aria-checked')).toBe('true')
})
