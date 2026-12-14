// ***********************************************************
// This example support/component.js is processed and
// loaded automatically before your test files.
//
// This is a great place to put global configuration and
// behavior that modifies Cypress.
//
// You can change the location of this file or turn off
// automatically serving support files with the
// 'supportFile' configuration option.
//
// You can read more here:
// https://on.cypress.io/configuration
// ***********************************************************

// Import commands.js using ES2015 syntax:
import './commands'

// Alternatively you can use CommonJS syntax:
// require('./commands')

// Import global styles
import '@shared-ui/assets/styles/main.scss'

import { mount } from 'cypress/vue'

Cypress.Commands.add('mount', mount)

// Account initialization and focus refreshes use the real favorites store.
// Component tests have no backend; keep this read-only mock out of E2E support.
beforeEach(() => {
  cy.intercept(
    { method: 'GET', pathname: '/api/v1/agents/me/favorites' },
    {
      statusCode: 200,
      body: { status: 'success', data: [] },
      headers: { 'cache-control': 'no-store' }
    }
  ).as('employeeFavorites')
})

// Example use:
// cy.mount(MyComponent)
