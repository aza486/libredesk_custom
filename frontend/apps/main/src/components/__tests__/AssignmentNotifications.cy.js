import { createPinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'
import mitt from 'mitt'
import { initI18n } from '@main/i18n'
import en from '../../../../../../i18n/en-US.json'
import NotificationPanel from '../sidebar/NotificationPanel.vue'
import { useNotificationStore } from '@main/stores/notification'

// The existing panel and real store/router. Server deadlines/cancellation are
// exercised by PostgreSQL integration tests, never by a simulated browser timer.
describe('Assignment notifications in the existing panel', () => {
  let store, router
  beforeEach(() => {
    const pinia = createPinia()
    router = createRouter({
      history: createMemoryHistory(),
      routes: [
        { path: '/', component: { render: () => null } },
        {
          path: '/inboxes/:type/conversation/:uuid',
          name: 'inbox-conversation',
          component: { render: () => null }
        }
      ]
    })
    const i18n = initI18n({ legacy: false, locale: 'en-US', messages: { 'en-US': en } })
    cy.intercept('PUT', '**/api/v1/notifications/*/read', { data: true }).as('read')
    cy.mount(NotificationPanel, {
      global: { plugins: [pinia, router, i18n], config: { globalProperties: { emitter: mitt() } } }
    }).then(() => {
      store = useNotificationStore(pinia)
    })
  })
  it('displays a delayed team event once, opens its ticket and marks it read', () => {
    const event = {
      id: 41,
      notification_type: 'assignment',
      conversation_uuid: 'ticket-41',
      title: 'A new ticket was assigned to team Support.',
      body: 'Ticket subject',
      is_read: false,
      created_at: new Date().toISOString()
    }
    cy.then(() => {
      store.addNotification(event)
      store.addNotification({ ...event })
    })
    cy.contains('A new ticket was assigned to team Support.').should('have.length', 1)
    cy.then(() => {
      expect(store.unreadCount).to.eq(1)
      expect(store.totalCount).to.eq(1)
    })
    cy.contains('A new ticket was assigned to team Support.').click()
    cy.wait('@read')
    cy.wrap(null).should(() => {
      expect(store.unreadCount).to.eq(0)
      expect(store.notifications[0].is_read).to.eq(true)
      expect(router.currentRoute.value.params.uuid).to.eq('ticket-41')
    })
  })
  it('removes previews on access revocation and ignores late events', () => {
    const event = {
      id: 42,
      notification_type: 'assignment',
      conversation_uuid: 'revoked',
      title: 'Restricted ticket',
      is_read: false,
      created_at: new Date().toISOString()
    }
    cy.then(() => store.addNotification(event))
    cy.contains('Restricted ticket').should('be.visible')
    cy.then(() => {
      store.removeConversationNotifications('revoked')
      store.addNotification(event)
    })
    cy.contains('Restricted ticket').should('not.exist')
    cy.then(() => {
      expect(store.unreadCount).to.eq(0)
      expect(store.totalCount).to.eq(0)
    })
  })
})
