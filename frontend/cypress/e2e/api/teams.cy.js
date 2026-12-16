describe('API: teams', () => {
  const stamp = Date.now()
  const name = `api-team-${stamp}`
  const renamed = `api-team-${stamp}-renamed`
  let teamId

  before(() => cy.login())
  beforeEach(() => cy.login())

  it('creates a team and persists every field', () => {
    cy.api('POST', '/api/v1/teams', {
      name,
      emoji: '🚀',
      timezone: 'Asia/Kolkata',
      conversation_assignment_type: 'Round robin',
      max_auto_assigned_conversations: 5
    }).then(({ status, body }) => {
      expect(status).to.eq(200)
      expect(body.status).to.eq('success')
      teamId = body.data.id
      expect(teamId).to.be.a('number')
      expect(body.data.name).to.eq(name)
      expect(body.data.emoji).to.eq('🚀')
      expect(body.data.timezone).to.eq('Asia/Kolkata')
      expect(body.data.conversation_assignment_type).to.eq('Round robin')
      expect(body.data.max_auto_assigned_conversations).to.eq(5)
      expect(body.data.business_hours_id).to.eq(null)
      expect(body.data.sla_policy_id).to.eq(null)
    })
  })

  it('reads the team back by id', () => {
    cy.api('GET', `/api/v1/teams/${teamId}`).then(({ status, body }) => {
      expect(status).to.eq(200)
      expect(body.data.name).to.eq(name)
      expect(body.data.timezone).to.eq('Asia/Kolkata')
      expect(body.data.max_auto_assigned_conversations).to.eq(5)
    })
  })

  it('lists the team', () => {
    cy.api('GET', '/api/v1/teams').then(({ status, body }) => {
      expect(status).to.eq(200)
      const rows = body.data.results || body.data
      expect(
        rows.some((t) => t.id === teamId),
        'created team in list'
      ).to.be.true
    })
  })

  it('lists the team in the compact list', () => {
    cy.api('GET', '/api/v1/teams/compact').then(({ status, body }) => {
      expect(status).to.eq(200)
      const rows = body.data.results || body.data
      const found = rows.find((t) => t.id === teamId)
      expect(found, 'created team in compact list').to.exist
      expect(found.name).to.eq(name)
      expect(found.emoji).to.eq('🚀')
    })
  })

  it('updates the team and the change persists', () => {
    cy.api('PUT', `/api/v1/teams/${teamId}`, {
      name: renamed,
      emoji: '🎯',
      timezone: 'Europe/Berlin',
      conversation_assignment_type: 'Manual',
      max_auto_assigned_conversations: 9
    })
      .its('status')
      .should('eq', 200)

    cy.api('GET', `/api/v1/teams/${teamId}`).then(({ body }) => {
      expect(body.data.name).to.eq(renamed)
      expect(body.data.emoji).to.eq('🎯')
      expect(body.data.timezone).to.eq('Europe/Berlin')
      expect(body.data.conversation_assignment_type).to.eq('Manual')
      expect(body.data.max_auto_assigned_conversations).to.eq(9)
    })
  })

  it('rejects a get with id 0', () => {
    cy.api('GET', '/api/v1/teams/0', null, { failOnStatusCode: false }).then(({ status, body }) => {
      expect(status).to.eq(400)
      expect(body.error_type).to.eq('InputException')
    })
  })

  it('fails a get on a team that does not exist', () => {
    cy.api('GET', '/api/v1/teams/99999999', null, { failOnStatusCode: false }).then(
      ({ status, body }) => {
        expect(status).to.be.gte(400)
        expect(body.message).to.match(/not found/i)
      }
    )
  })

  // Historical regression: An empty name is accepted and a nameless team is created.
  it('rejects a create with an empty name', () => {
    cy.api(
      'POST',
      '/api/v1/teams',
      {
        name: '',
        timezone: 'Asia/Kolkata',
        conversation_assignment_type: 'Round robin'
      },
      { failOnStatusCode: false }
    ).then(({ status, body }) => {
      expect(status).to.eq(400)
      expect(body.error_type).to.eq('InputException')
    })
  })

  // Historical regression: A missing timezone is accepted and stored as an empty string.
  it('rejects a create with no timezone', () => {
    cy.api(
      'POST',
      '/api/v1/teams',
      {
        name: `notz-${stamp}`,
        conversation_assignment_type: 'Round robin'
      },
      { failOnStatusCode: false }
    ).then(({ status, body }) => {
      expect(status).to.eq(400)
      expect(body.error_type).to.eq('InputException')
    })
  })

  // Historical regression: Any string is accepted as a timezone, no IANA zone check.
  it('rejects a create with an unknown timezone', () => {
    cy.api(
      'POST',
      '/api/v1/teams',
      {
        name: `badtz-${stamp}`,
        timezone: 'Not/AZone',
        conversation_assignment_type: 'Round robin'
      },
      { failOnStatusCode: false }
    ).then(({ status, body }) => {
      expect(status).to.eq(400)
      expect(body.error_type).to.eq('InputException')
    })
  })

  // Historical regression: An assignment type outside the enum returns 500 GeneralException.
  it('rejects a create with an unknown conversation assignment type', () => {
    cy.api(
      'POST',
      '/api/v1/teams',
      {
        name: `badassign-${stamp}`,
        timezone: 'Asia/Kolkata',
        conversation_assignment_type: 'Nonsense'
      },
      { failOnStatusCode: false }
    ).then(({ status, body }) => {
      expect(status).to.eq(400)
      expect(body.error_type).to.eq('InputException')
    })
  })

  // Historical regression: A name over the column length returns 500 GeneralException.
  it('rejects a create with an over long name', () => {
    cy.api(
      'POST',
      '/api/v1/teams',
      {
        name: 't'.repeat(200),
        timezone: 'Asia/Kolkata',
        conversation_assignment_type: 'Round robin'
      },
      { failOnStatusCode: false }
    ).then(({ status, body }) => {
      expect(status).to.eq(400)
      expect(body.error_type).to.eq('InputException')
    })
  })

  // Historical regression: A duplicate name returns 500 GeneralException.
  it('rejects a duplicate name', () => {
    cy.api(
      'POST',
      '/api/v1/teams',
      {
        name: renamed,
        timezone: 'Asia/Kolkata',
        conversation_assignment_type: 'Round robin'
      },
      { failOnStatusCode: false }
    ).then(({ status, body }) => {
      expect(status).to.eq(409)
      expect(body.error_type).to.eq('ConflictException')
    })
  })

  // Historical regression: Updating a team that does not exist returns 500 GeneralException.
  it('404s on an update to a team that does not exist', () => {
    cy.api(
      'PUT',
      '/api/v1/teams/99999999',
      {
        name: 'nope',
        timezone: 'Asia/Kolkata',
        conversation_assignment_type: 'Manual'
      },
      { failOnStatusCode: false }
    ).then(({ status, body }) => {
      expect(status).to.eq(404)
      expect(body.error_type).to.eq('NotFoundException')
    })
  })

  // Missing-resource DELETE is deliberately idempotent and must not mutate survivors.
  it('succeeds idempotently when deleting a missing team', () => {
    cy.api('GET', '/api/v1/teams').then(({ body: before }) => {
      cy.api('DELETE', '/api/v1/teams/99999999', null, { failOnStatusCode: false })
        .its('status')
        .should('eq', 200)
      cy.api('GET', '/api/v1/teams').then(({ body: after }) => {
        expect(after.data).to.deep.eq(before.data)
      })
    })
  })

  it('deletes the team', () => {
    cy.api('DELETE', `/api/v1/teams/${teamId}`).its('status').should('eq', 200)
    cy.api('GET', `/api/v1/teams/${teamId}`, null, { failOnStatusCode: false })
      .its('status')
      .should('be.gte', 400)
  })
})
