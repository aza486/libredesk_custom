import { createPinia } from 'pinia'
import { defineComponent, h, ref } from 'vue'
import { TooltipProvider } from '@shared-ui/components/ui/tooltip'
import { initI18n } from '@main/i18n'
import en from '../../../../../../i18n/en-US.json'
import UserMultiSelect from '../combobox/UserMultiSelect.vue'
import ConversationEditor from '../editor/ConversationEditor.vue'
import { buildMentionSuggestions, editorMentionIDs } from '../editor/mentionItems'

const employees = Array.from({ length: 32 }, (_, i) => ({
  value: String(i + 300),
  id: i + 300,
  label: `Employee ${String(i + 1).padStart(2, '0')}`,
  first_name: 'Employee',
  last_name: String(i + 1).padStart(2, '0'),
  type: 'agent',
  enabled: true
}))
function plugins() {
  return [createPinia(), initI18n({ legacy: false, locale: 'en-US', messages: { 'en-US': en } })]
}
describe('All employees in existing controls', () => {
  it('selects the full scope during search, supports removal and recalculates the all checkmark', () => {
    const Harness = defineComponent({
      setup() {
        const selected = ref([employees[0]])
        return () =>
          h(UserMultiSelect, {
            items: employees,
            allowAll: true,
            modelValue: selected.value,
            'onUpdate:modelValue': (value) => {
              selected.value = value
            }
          })
      }
    })
    cy.mount(Harness, { global: { plugins: plugins() } })
    cy.get('[aria-label$=" entfernen"]').should('have.length', 1)
    cy.get('[role="combobox"]').click()
    cy.get('[cmdk-input-wrapper] input').type('Employee 32')
    cy.contains('[role="option"]', 'All').should('be.visible').click()
    cy.get('[aria-label$=" entfernen"]').should('have.length', 32)
    cy.contains('[role="option"]', 'All').find('svg').last().should('have.class', 'opacity-100')
    cy.get('body').type('{esc}')
    cy.get('[role="combobox"]').should('have.attr', 'aria-expanded', 'false')
    cy.get('[aria-label="Employee 12 entfernen"]').click()
    cy.get('[aria-label$=" entfernen"]').should('have.length', 31)
    cy.get('[role="combobox"]').click()
    cy.contains('[role="option"]', 'All').find('svg').last().should('have.class', 'opacity-0')
    cy.get('[cmdk-input-wrapper] input').clear()
    cy.get('[cmdk-input-wrapper] input').should('have.value', '')
    cy.get('[cmdk-input-wrapper] input').type('Employee 12')
    cy.get('[cmdk-input-wrapper] input').should('have.value', 'Employee 12')
    // Click the employee label, never the independent favorite button in this option.
    cy.contains('[role="option"] span', /^Employee 12$/)
      .should('be.visible')
      .click()
    cy.get('[aria-label$=" entfernen"]').should('have.length', 32)
    cy.contains('[role="option"]', 'All').find('svg').last().should('have.class', 'opacity-100')
  })
  it('inserts compact individual mentions for the full scope and allows removing one from the same dropdown', () => {
    const changed = cy.spy().as('mentions')
    const Harness = defineComponent({
      setup() {
        const html = ref(''),
          text = ref('')
        return () =>
          h(TooltipProvider, null, {
            default: () =>
              h(ConversationEditor, {
                htmlContent: html.value,
                textContent: text.value,
                messageType: 'private_note',
                enableMentions: true,
                getSuggestions: (query, editor) =>
                  buildMentionSuggestions(
                    employees,
                    ['331'],
                    query,
                    'All',
                    editorMentionIDs(editor)
                  ),
                'onUpdate:htmlContent': (value) => {
                  html.value = value
                },
                'onUpdate:textContent': (value) => {
                  text.value = value
                },
                onMentionsChanged: changed
              })
          })
      }
    })
    cy.mount(Harness, { global: { plugins: plugins() } })
    cy.get('[contenteditable="true"]').type('@Employee 01')
    cy.contains('.mention-item', 'Employee 01').click()
    cy.get('[contenteditable="true"]').type('@')
    cy.get('.mention-list .mention-item').should('have.length', 26)
    cy.get('.mention-list .mention-item').first().should('contain', 'All').click()
    cy.get('[contenteditable="true"] .ld-mention').should('have.length', 32)
    cy.get('[contenteditable="true"] [data-compact="true"]').should('have.length', 31)
    cy.get('[contenteditable="true"]').type('@Employee 12')
    cy.contains('.mention-item', 'All').should('have.attr', 'aria-pressed', 'true')
    cy.contains('.mention-item', 'Employee 12').click()
    cy.get('[contenteditable="true"] .ld-mention').should('have.length', 31)
    cy.get('[contenteditable="true"] [data-id="311"]').should('not.exist')
    cy.get('[contenteditable="true"]').type('@')
    cy.contains('.mention-item', 'All').should('have.attr', 'aria-pressed', 'false')
    cy.get('@mentions').should((spy) => {
      const recipients = spy.lastCall.args[0]
      expect(recipients).to.have.length(31)
      expect(new Set(recipients.map((u) => u.id)).size).to.equal(31)
    })
  })
})
