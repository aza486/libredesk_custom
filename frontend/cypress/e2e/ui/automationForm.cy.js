// Edit/reload/delete cases create their own real API fixtures; UI creation remains tested.

const stamp = Date.now()
const ruleName = `Cypress Rule ${stamp}`
const renamedRule = `Cypress Rule ${stamp} edited`
const ruleDescription = `Rule from the automation form spec ${stamp}`
const conditionValue = `cypress subject ${stamp}`
const noteBody = `Private note from the automation form spec ${stamp}`
const newPath = '/admin/automations/new'
const listPath = '/admin/automations'

// Condition and action rows are not vee-validate fields, so they have no name attribute.
const conditionRows = () => cy.get('div.flex.space-x-5.items-start')
const actionRows = () => cy.get('div.flex.items-start.justify-between.gap-5')

const pickOption = (trigger, optionText) => {
  cy.contains('button[role="combobox"]', trigger).click()
  cy.contains('[role="option"]', optionText).click()
}

const openRule = (id) => {
  cy.visit(`${listPath}/${id}/edit`)
  cy.get('input[name="name"]').should('not.have.value', '')
}

const assertSavedRule = () => {
  cy.get('input[name="name"]').should('have.value', ruleName)
  cy.get('input[name="description"]').should('have.value', ruleDescription)
  cy.get('select[name="type"]').should('have.value', 'new_conversation')

  conditionRows().should('have.length', 1)
  conditionRows().eq(0).find('button[role="combobox"]').eq(0).should('contain.text', 'Subject')
  conditionRows().eq(0).find('button[role="combobox"]').eq(1).should('contain.text', 'equals')
  conditionRows().eq(0).find('input[type="text"]').should('have.value', conditionValue)

  actionRows().should('have.length', 1)
  actionRows().eq(0).find('button[role="combobox"]').should('contain.text', 'Add private note')
  cy.get('.tiptap.ProseMirror').should('contain.text', noteBody)
}

describe('Automation form', () => {
  let ruleId

  const prepareRule = (name = ruleName) => {
    return cy
      .api(
        'POST',
        '/api/v1/automations/rules',
        {
          name,
          description: ruleDescription,
          type: 'new_conversation',
          enabled: false,
          events: [],
          rules: [
            {
              groups: [
                {
                  rules: [
                    {
                      field: 'subject',
                      field_type: 'conversation',
                      operator: 'equals',
                      value: conditionValue
                    }
                  ],
                  logical_op: 'OR'
                },
                { rules: [], logical_op: 'OR' }
              ],
              actions: [{ type: 'send_private_note', value: [noteBody] }],
              group_operator: 'OR'
            }
          ]
        },
        { failOnStatusCode: false, log: false }
      )
      .then(({ status, body }) => {
        expect(status, 'synthetic rule fixture HTTP status').to.eq(200)
        expect(body.data.id, 'synthetic rule fixture ID').to.be.a('number')
        ruleId = body.data.id
      })
  }

  beforeEach(() => {
    ruleId = undefined
    cy.viewport(1280, 900)
    cy.login()
  })

  afterEach(() => {
    if (ruleId !== undefined) {
      cy.api('DELETE', `/api/v1/automations/rules/${ruleId}`, null, { log: false })
        .its('status')
        .should('eq', 200)
    }
  })

  it('creates a rule with a condition and an action', () => {
    cy.intercept('POST', '**/api/v1/automations/rules').as('createRule')

    cy.visit(newPath)

    cy.get('input[name="name"]').type(ruleName)
    cy.get('input[name="description"]').type(ruleDescription)
    cy.get('select[name="type"]').siblings('button[role="combobox"]').click()
    cy.contains('[role="option"]', 'New conversation').click()

    cy.contains('button', 'Add condition').first().click()
    conditionRows().should('have.length', 1)
    pickOption('Select field', 'Subject')
    pickOption('Select operator', /^equals$/)
    conditionRows().eq(0).find('input[type="text"]').type(conditionValue)

    cy.contains('button', 'Add action').click()
    actionRows().should('have.length', 1)
    pickOption('Select action', 'Add private note')
    cy.get('.tiptap.ProseMirror').click()
    cy.get('.tiptap.ProseMirror').type(noteBody)

    cy.get('button[type="submit"]').click()
    cy.wait('@createRule').then(({ response }) => {
      expect(response, 'UI create response').to.exist
      expect(response.statusCode, 'UI create HTTP status').to.eq(200)
      expect(response.body.data.id, 'UI-created rule ID').to.be.a('number')
      ruleId = response.body.data.id
    })

    cy.location('pathname').should('eq', listPath)
    cy.contains(ruleName).should('exist')
    cy.then(() => openRule(ruleId))
    assertSavedRule()
  })

  it('loads the saved condition and action back into the edit form', () => {
    prepareRule()

    cy.then(() => openRule(ruleId))

    assertSavedRule()
  })

  it('adds and removes a condition row without submitting the form', () => {
    prepareRule()
    cy.then(() => cy.intercept('PUT', `**/api/v1/automations/rules/${ruleId}`).as('updateRule'))

    cy.then(() => openRule(ruleId))
    conditionRows().should('have.length', 1)

    cy.contains('button', 'Add condition').first().click()
    conditionRows().should('have.length', 2)

    conditionRows().eq(1).find('button[aria-label="Close"]').click()
    cy.get('@updateRule.all').should('have.length', 0)

    conditionRows().should('have.length', 1)
    conditionRows().eq(0).find('input[type="text"]').should('have.value', conditionValue)
    cy.then(() => cy.location('pathname').should('eq', `${listPath}/${ruleId}/edit`))
  })

  it('persists a changed name', () => {
    prepareRule()
    cy.then(() => cy.intercept('PUT', `**/api/v1/automations/rules/${ruleId}`).as('updateRule'))

    cy.then(() => openRule(ruleId))
    cy.get('input[name="name"]').should('have.value', ruleName).clear()
    cy.get('input[name="name"]').type(renamedRule)
    cy.get('button[type="submit"]').click()
    cy.wait('@updateRule').its('response.statusCode').should('eq', 200)

    cy.then(() => openRule(ruleId))
    cy.get('input[name="name"]').should('have.value', renamedRule)
    conditionRows().eq(0).find('input[type="text"]').should('have.value', conditionValue)
  })

  it('rejects a submit with no name', () => {
    cy.intercept('POST', '**/api/v1/automations/rules').as('createRule')

    cy.visit(newPath)
    cy.get('button[type="submit"]').click()

    cy.contains(/required/i).should('exist')
    cy.get('input[name="name"]').should('have.attr', 'aria-invalid', 'true')
    cy.get('@createRule.all').should('have.length', 0)
    cy.location('pathname').should('eq', newPath)
  })

  it('rejects a rule with no condition', () => {
    cy.intercept('POST', '**/api/v1/automations/rules').as('createRule')

    cy.visit(newPath)
    cy.get('input[name="name"]').type(`${ruleName} no condition`)
    cy.get('select[name="type"]').siblings('button[role="combobox"]').click()
    cy.contains('[role="option"]', 'New conversation').click()
    cy.get('button[type="submit"]').click()

    cy.contains('Please add at least one condition.').should('exist')
    cy.get('@createRule.all').should('have.length', 0)
    cy.location('pathname').should('eq', newPath)
  })

  it('deletes the rule', () => {
    prepareRule(renamedRule)
    cy.then(() => cy.intercept('DELETE', `**/api/v1/automations/rules/${ruleId}`).as('deleteRule'))

    cy.visit(listPath)
    cy.contains('div.box', renamedRule).find('button[aria-haspopup="menu"]').click()
    cy.get('[role="menuitem"]').contains('Delete').click()
    cy.get('[role="alertdialog"]').contains('button', 'Delete').click()

    cy.wait('@deleteRule').its('response.statusCode').should('eq', 200)
    cy.contains(renamedRule).should('not.exist')
  })
})
