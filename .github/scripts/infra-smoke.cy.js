describe('Synthetic infrastructure transport', () => {
  it('starts Electron and loads synthetic HTTP through loopback', () => {
    expect(Cypress.browser.name).to.equal('electron')
    cy.visit('/')
    cy.contains('PIXELDESK_SYNTHETIC_INFRA').should('be.visible')
  })

  it('upgrades HTTP and echoes a synthetic WebSocket frame', () => {
    cy.visit('/')
    cy.window().then(
      (window) =>
        new Cypress.Promise((resolve, reject) => {
          const socket = new window.WebSocket('ws://localhost:9000/ws')
          const timer = window.setTimeout(() => {
            socket.close()
            reject(new Error('Synthetic WebSocket timeout'))
          }, 3000)
          socket.onopen = () => socket.send('PIXELDESK_SYNTHETIC_INFRA')
          socket.onmessage = ({ data }) => {
            window.clearTimeout(timer)
            socket.close()
            if (data === 'PIXELDESK_SYNTHETIC_INFRA') resolve()
            else reject(new Error('Synthetic WebSocket payload mismatch'))
          }
          socket.onerror = () => {
            window.clearTimeout(timer)
            socket.close()
            reject(new Error('Synthetic WebSocket transport failed'))
          }
        })
    )
  })
})
