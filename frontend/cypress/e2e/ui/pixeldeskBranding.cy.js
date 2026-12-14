describe('PixelDesk packed runtime assets', () => {
  const expectPackedFile = (url, source, contentType, signature) => {
    cy.readFile(source, 'binary', { log: false }).then((expected) => {
      cy.request({ url, encoding: 'binary', log: false }).then(({ status, headers, body }) => {
        expect(status, url).to.eq(200)
        expect(headers['content-type'], url).to.match(contentType)
        expect(body === expected, `exact packed bytes: ${url}`).to.eq(true)
        expect(
          [...body.slice(0, signature.length)].map((char) => char.charCodeAt(0)),
          url
        ).to.deep.eq(signature)
      })
    })
  }

  it('serves the branded login page and binary-packaged public assets', () => {
    cy.visit('/')
    cy.title().should('contain', 'PixelDesk')
    cy.get('#login-container').should('contain', 'PixelDesk')
    cy.get('link[rel="icon"]').should('have.attr', 'href', '/static/public/favicon.ico')
    expectPackedFile(
      '/static/public/logo.png',
      '../static/public/logo.png',
      /^image\/png/,
      [137, 80, 78, 71, 13, 10, 26, 10]
    )
    expectPackedFile(
      '/static/public/favicon.ico',
      '../static/public/favicon.ico',
      /^image\/(?:x-icon|vnd.microsoft.icon)/,
      [0, 0, 1, 0]
    )
    expectPackedFile(
      '/static/public/launcher-logo.png',
      '../static/public/launcher-logo.png',
      /^image\/png/,
      [137, 80, 78, 71, 13, 10, 26, 10]
    )
    cy.readFile('../static/public/logo.svg', 'utf8', { log: false }).then((expected) => {
      cy.request('/static/public/logo.svg').then(({ status, headers, body }) => {
        expect(status).to.eq(200)
        expect(headers['content-type']).to.include('image/svg+xml')
        expect(body)
          .to.eq(expected)
          .and.match(/<svg\b/)
        expect(body).not.to.match(/<!doctype html|<html\b/i)
      })
    })
    cy.readFile('../static/widget.js', 'utf8', { log: false }).then((expected) => {
      cy.request('/widget.js').then(({ status, headers, body }) => {
        expect(status).to.eq(200)
        expect(headers['content-type']).to.include('application/javascript')
        expect(body === expected, 'exact packed widget bytes').to.eq(true)
        expect(body).to.include('PixelDesk Chat Widget')
        expect(body).to.include("'/static/public/launcher-logo.png'")
      })
    })
  })
})
