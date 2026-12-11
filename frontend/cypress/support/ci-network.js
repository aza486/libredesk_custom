// CI-only browser guard. Keep existing application/test behavior for loopback.
function guardNetwork() {
  // Later explicit test stubs run first (Cypress's default reverse ordering).
  // Unstubbed external traffic must reach this guard before a network request.
  cy.intercept({ url: /^https?:\/\// }, (request) => {
    const url = new URL(request.url)
    if (!['localhost', '127.0.0.1', '[::1]'].includes(url.hostname)) {
      request.destroy()
      throw new Error('External browser traffic is forbidden in synthetic CI')
    }
    // No continue(): preserve any other matching test intercepts.
  })
}

before(guardNetwork)
beforeEach(guardNetwork)
