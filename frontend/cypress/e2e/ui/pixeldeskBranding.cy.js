describe('PixelDesk packed runtime assets', () => {
  it('serves the branded login page and binary-packaged public assets', () => {
    cy.visit('/')
    cy.title().should('contain', 'PixelDesk')
    cy.request('/logo.png').its('headers.content-type').should('include', 'image/png')
    cy.request('/favicon.ico').its('status').should('eq', 200)
    cy.request('/widget.js').its('status').should('eq', 200)
  })
})
