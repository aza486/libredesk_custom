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
let activePhase = 'SYNTHETIC_ALL_EMPLOYEES: mount'
function testPhase(message) {
  cy.log(message)
  // Update when this phase actually executes, not while commands are queued.
  cy.then(() => {
    activePhase = message
  })
}

const trigger = () => cy.get('button[role="combobox"]').should('have.length', 1)
const searchField = () =>
  cy.get('[cmdk-input-wrapper] input[role="combobox"]').should('have.length', 1)
const allOption = () =>
  cy
    .get('[role="option"]')
    .filter((_, option) => option.textContent.trim() === 'All')
    .should('have.length', 1)
const allCheckmark = () =>
  allOption().find('svg.opacity-0, svg.opacity-100').should('have.length', 1)
const exactLabel = (selector, label) =>
  cy
    .get(`${selector} span`)
    .filter((_, element) => element.textContent.trim() === label)
    .should('have.length', 1)
const mentionOption = (label) =>
  exactLabel('.mention-list button.mention-item', label)
    .closest('button.mention-item')
    .should('have.length', 1)
const editor = () => cy.get('[contenteditable="true"]').should('have.length', 1)

describe('All employees in existing controls', () => {
  beforeEach(() => {
    activePhase = 'SYNTHETIC_ALL_EMPLOYEES: mount'
    // Test-scoped annotation reaches headless CI output. Always rethrow the
    // original failure; never suppress it or change the test outcome.
    cy.on('fail', (error) => {
      error.message += `\nTest phase: ${activePhase}`
      throw error
    })
  })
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
    testPhase('SYNTHETIC_ALL_EMPLOYEES: open initial selection')
    trigger().should('have.attr', 'aria-expanded', 'false')
    trigger().click()
    searchField().type('Employee 32')
    testPhase('SYNTHETIC_ALL_EMPLOYEES: select All during search')
    allOption().should('be.visible').click()
    cy.get('[aria-label$=" entfernen"]').should('have.length', 32)
    allCheckmark().should('have.class', 'opacity-100')
    testPhase('SYNTHETIC_ALL_EMPLOYEES: close selection with Escape')
    searchField().type('{esc}')
    trigger().should('have.attr', 'aria-expanded', 'false')
    cy.get('[cmdk-input-wrapper] input[role="combobox"]').should('not.exist')
    cy.get('[role="option"]').should('not.exist')
    testPhase('SYNTHETIC_ALL_EMPLOYEES: remove Employee 12')
    cy.get('button[aria-label="Employee 12 entfernen"]').should('have.length', 1).click()
    cy.get('[aria-label$=" entfernen"]').should('have.length', 31)
    testPhase('SYNTHETIC_ALL_EMPLOYEES: reopen selection with 31 employees')
    trigger().should('have.attr', 'aria-expanded', 'false')
    trigger().click()
    allCheckmark().should('have.class', 'opacity-0')
    searchField().clear()
    searchField().should('have.value', '')
    searchField().type('Employee 12')
    searchField().should('have.value', 'Employee 12')
    testPhase('SYNTHETIC_ALL_EMPLOYEES: select exact Employee 12 label')
    // Click the employee label, never the independent favorite button in this option.
    exactLabel('[role="option"]', 'Employee 12').should('be.visible').click()
    cy.get('[aria-label$=" entfernen"]').should('have.length', 32)
    allCheckmark().should('have.class', 'opacity-100')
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
    editor().type('@Employee 01')
    testPhase('SYNTHETIC_ALL_MENTIONS: select Employee 01')
    mentionOption('Employee 01').should('be.visible').click()
    editor().type('@')
    cy.get('.mention-list .mention-item').should('have.length', 26)
    cy.get('.mention-list button.mention-item').should((items) => {
      expect(items[0].textContent).to.contain('All')
    })
    testPhase('SYNTHETIC_ALL_MENTIONS: select All')
    mentionOption('All').should('be.visible').click()
    cy.get('[contenteditable="true"] .ld-mention').should('have.length', 32)
    cy.get('[contenteditable="true"] [data-compact="true"]').should('have.length', 31)
    editor().type('@Employee 12')
    mentionOption('All').should('have.attr', 'aria-pressed', 'true')
    testPhase('SYNTHETIC_ALL_MENTIONS: remove Employee 12')
    mentionOption('Employee 12').should('be.visible').click()
    cy.get('[contenteditable="true"] .ld-mention').should('have.length', 31)
    cy.get('[contenteditable="true"] [data-id="311"]').should('not.exist')
    editor().type('@')
    mentionOption('All').should('have.attr', 'aria-pressed', 'false')
    cy.get('@mentions').should((spy) => {
      const recipients = spy.lastCall.args[0]
      expect(recipients).to.have.length(31)
      expect(new Set(recipients.map((u) => u.id)).size).to.equal(31)
    })
  })
})
