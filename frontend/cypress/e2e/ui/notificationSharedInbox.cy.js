// Run only against the disposable validation app and its synthetic mailbox.
describe('Shared notification and internal mailbox', () => {
  const smtpKeys = [
    'host',
    'port',
    'username',
    'password',
    'max_conns',
    'idle_timeout',
    'wait_timeout',
    'auth_protocol',
    'max_msg_retries',
    'tls_type',
    'tls_skip_verify',
    'hello_hostname'
  ]
  const settingsPath = '/api/v1/settings/notifications/email'
  let smtpBefore, publicInbox, privateInbox, ownerID, createdTeamID, fixtureStamp
  let settingsChanged, ownerBefore
  const ownerEmail = 'notification-fixture-owner@cypress.test'
  const ownerFields = [
    'id',
    'email',
    'first_name',
    'last_name',
    'enabled',
    'type',
    'roles',
    'permissions'
  ]
  const rememberOwner = (owner) => {
    expect(owner.id, 'active synthetic owner ID').to.be.a('number').and.be.greaterThan(0)
    expect(owner.type).to.eq('agent')
    expect(owner.enabled).to.eq(true)
    expect(owner.deleted_at).not.to.be.ok
    expect(owner.roles).to.include('Agent')
    ownerID = owner.id
    ownerBefore = Cypress._.pick(owner, ownerFields)
  }
  const resolveOwner = () =>
    cy.api('GET', '/api/v1/agents').then(({ body }) => {
      const agents = body.data.results || body.data
      expect(agents).to.be.an('array')
      // Prefer a stable fixture from this spec or the known CreateConversation CI fixture.
      // Never borrow arbitrary users, and never update/delete a borrowed employee.
      const dedicated = agents.find((agent) => agent.email === ownerEmail)
      if (dedicated) {
        expect(dedicated.first_name).to.eq('Synthetic')
        expect(dedicated.last_name).to.eq('Mailbox owner')
        return cy
          .api('GET', `/api/v1/agents/${dedicated.id}`)
          .then(({ body }) => rememberOwner(body.data))
      }
      const existing = agents.find(
        (agent) =>
          agent.type === 'agent' &&
          agent.enabled === true &&
          !agent.deleted_at &&
          agent.first_name === 'CreateConv' &&
          /^createconv\.agent\.[0-9]+@example\.com$/.test(agent.email)
      )
      if (existing) {
        return cy
          .api('GET', `/api/v1/agents/${existing.id}`)
          .then(({ body }) => rememberOwner(body.data))
      }
      // Running this spec/test alone needs no predecessor. Keep one stable active
      // owner until the disposable DB is removed: soft-deleted inboxes retain owners.
      return cy
        .api('POST', '/api/v1/agents', {
          first_name: 'Synthetic',
          last_name: 'Mailbox owner',
          email: ownerEmail,
          roles: ['Agent'],
          enabled: true,
          send_welcome_email: false
        })
        .then(({ body }) => rememberOwner(body.data))
    })
  const selectSharedInbox = () => {
    cy.intercept('GET', `**${settingsPath}`).as('notificationSettings')
    cy.intercept('PUT', `**${settingsPath}`).as('saveSharedMailbox')
    cy.visit('/admin/notification')
    cy.wait('@notificationSettings').its('response.statusCode').should('eq', 200)
    cy.get('[data-testid="notification-inbox"]').click()
    cy.contains('[role="option"]', `${publicInbox.name} — ${publicInbox.from}`).click()
    cy.get('input[name="team_contact_email"]').should('not.exist')
    cy.get('input[name="host"]').should('not.exist')
    cy.then(() => {
      settingsChanged = true
    })
    cy.get('button[type="submit"]').click()
    cy.wait('@saveSharedMailbox').its('response.statusCode').should('eq', 200)
  }
  beforeEach(() => {
    cy.viewport(1280, 850)
    cy.login()
    publicInbox = privateInbox = smtpBefore = undefined
    ownerID = createdTeamID = ownerBefore = undefined
    settingsChanged = false
    fixtureStamp = `${Date.now()}-${Cypress._.uniqueId()}`
    cy.api('GET', settingsPath, undefined, { log: false }).then(({ body }) => {
      smtpBefore = body.data
      // The update API cannot restore a missing/null UUID's legacy fallback mode.
      // Refuse to alter an existing implicit routing choice in non-fresh environments.
      if (smtpBefore['notification.email.inbox_uuid'] == null) {
        expect(
          smtpBefore['notification.email.effective_inbox_uuid'],
          'fresh runtime has no implicit routing choice'
        ).to.eq('')
      }
    })
    resolveOwner()
    const createInbox = (personal) =>
      cy
        .then(() =>
          cy.api('POST', '/api/v1/inboxes', {
            name: `${personal ? 'Private' : 'Public'} notification ${fixtureStamp}`,
            channel: 'email',
            enabled: true,
            access_mode: personal ? 'personal' : 'public',
            ...(personal ? { owner_user_ids: [ownerID] } : {}),
            from: `notification-${personal ? 'private' : 'public'}-${fixtureStamp}@example.test`,
            config: {
              auth_type: 'password',
              imap: [],
              smtp: [
                {
                  host: Cypress.expose('SMTP_HOST') || 'mailhog',
                  port: Number(Cypress.expose('SMTP_PORT') || 1025),
                  auth_protocol: 'none',
                  tls_type: 'none',
                  max_conns: 2,
                  max_msg_retries: 1,
                  idle_timeout: '5s',
                  pool_wait_timeout: '5s'
                }
              ]
            }
          })
        )
        .its('body.data')
        .then((inbox) => {
          if (personal) privateInbox = inbox
          else publicInbox = inbox
        })
    createInbox(false)
    createInbox(true)
  })
  afterEach(() => {
    // Restore only the two fields this spec changes. Never send a masked SMTP password.
    cy.then(() => {
      if (!settingsChanged) return
      return cy
        .api(
          'PUT',
          settingsPath,
          {
            'notification.email.inbox_uuid': smtpBefore['notification.email.inbox_uuid'] ?? '',
            'notification.email.email_address': smtpBefore['notification.email.email_address']
          },
          { log: false }
        )
        .its('status')
        .should('eq', 200)
    })
    cy.then(() => {
      if (!smtpBefore) return
      return cy.api('GET', settingsPath, undefined, { log: false }).then(({ body }) => {
        for (const key of smtpKeys) {
          expect(body.data[`notification.email.${key}`], `cleanup preserved ${key}`).to.eq(
            smtpBefore[`notification.email.${key}`]
          )
        }
        expect(body.data['notification.email.email_address']).to.eq(
          smtpBefore['notification.email.email_address']
        )
        expect(body.data['notification.email.inbox_uuid'] ?? '').to.eq(
          smtpBefore['notification.email.inbox_uuid'] ?? ''
        )
      })
    })
    cy.then(() => {
      if (createdTeamID) return cy.api('DELETE', `/api/v1/teams/${createdTeamID}`)
    })
    cy.then(() => {
      if (privateInbox) return cy.api('DELETE', `/api/v1/inboxes/${privateInbox.id}`)
    })
    cy.then(() => {
      if (publicInbox) return cy.api('DELETE', `/api/v1/inboxes/${publicInbox.id}`)
    })
    cy.then(() => {
      if (!ownerBefore) return
      return cy.api('GET', `/api/v1/agents/${ownerID}`).then(({ body }) => {
        expect(
          Cypress._.pick(body.data, ownerFields),
          'fixture owner remains active and unchanged'
        ).to.deep.eq(ownerBefore)
      })
    })
  })

  it('selects a mailbox without a team recipient and reloads without restart', () => {
    selectSharedInbox()
    cy.reload()
    cy.get('[data-testid="notification-inbox"]').should('contain', publicInbox.name)
    cy.get('input[name="team_contact_email"]').should('not.exist')
    cy.api('GET', settingsPath, undefined, { log: false }).then(({ body }) => {
      for (const key of smtpKeys)
        expect(body.data[`notification.email.${key}`], `preserved ${key}`).to.eq(
          smtpBefore[`notification.email.${key}`]
        )
      expect(body.data['notification.email.email_address']).to.eq(publicInbox.from)
      expect(body.data['notification.email.inbox_uuid']).to.eq(publicInbox.uuid)
    })
    cy.request('/api/v1/settings/general').then(({ body }) => {
      expect(body.data['app.restart_required']).not.to.eq(true)
    })
  })

  it('shows the existing mailbox selector on a narrow screen', () => {
    cy.viewport(390, 844)
    cy.intercept('GET', `**${settingsPath}`).as('loadedOptions')
    cy.visit('/admin/notification')
    cy.wait('@loadedOptions')
    cy.get('[data-testid="notification-inbox"]').should('be.visible').click()
    cy.get('[role="option"]')
      .contains(`${publicInbox.name} — ${publicInbox.from}`)
      .should('be.visible')
    cy.get('[role="option"]').should('not.contain', privateInbox.name)
  })

  it('creates a real team-only ticket and stores a visible follow-up without email controls', () => {
    let teamID, uuid
    const teamName = `Stored team ${fixtureStamp}`
    const ticketSubject = `Stored-only browser ticket ${fixtureStamp}`
    cy.api('POST', '/api/v1/teams', {
      name: teamName,
      emoji: '🧪',
      conversation_assignment_type: 'Manual',
      timezone: 'UTC'
    }).then(({ body }) => {
      teamID = createdTeamID = body.data.id
    })
    cy.then(() => {
      settingsChanged = true
    })
    cy.api('PUT', settingsPath, { 'notification.email.inbox_uuid': '' }, { log: false })
    cy.then(() =>
      cy.api(
        'POST',
        '/api/v1/conversations',
        {
          team_id: teamID,
          initiator: 'agent',
          subject: ticketSubject,
          content: '<p>Synthetic rejected team ticket</p>',
          custom_attributes: { private: true, internal: true }
        },
        { failOnStatusCode: false }
      )
    ).then(({ status, body }) => {
      expect(status).to.eq(400)
      expect(body.error_type).to.eq('InputException')
      expect(body.message).to.eq(
        'No internal inbox selected in Admin > Notifications; explicit admin configuration disables the legacy inbox fallback'
      )
    })
    selectSharedInbox()
    cy.visit('/inboxes/all')
    cy.contains('New conversation').click()
    cy.get('[role="dialog"]').contains('button', 'Internes Ticket').click()
    cy.get('[role="dialog"]').contains('button[role="combobox"]', 'Select team').click()
    cy.get('[role="option"]').contains(teamName).click()
    cy.get('[role="dialog"] input[name="subject"]').type(ticketSubject)
    cy.get('[role="dialog"] .tiptap.ProseMirror').type('Original stored team message')
    cy.intercept('POST', '**/api/v1/conversations').as('createTeam')
    cy.get('[role="dialog"] button[type="submit"]').click()
    cy.wait('@createTeam').then(({ response, request }) => {
      expect(response.statusCode).to.eq(200)
      expect(request.body).not.to.have.property('contact_email')
      expect(request.body.custom_attributes).to.deep.eq({ private: true, internal: true })
      expect(response.body.data.contact_id).to.eq(0)
      expect(response.body.data.assigned_team_id).to.eq(teamID)
      uuid = response.body.data.uuid
      cy.visit(`/inboxes/all/conversation/${uuid}`)
    })
    cy.contains('Original stored team message').should('be.visible')
    cy.get('[data-testid="stored-internal-message"]').should('contain', 'no email delivery')
    cy.contains('button', 'Store internally').should('be.visible')
    cy.contains('label', /^TO:$/).should('not.exist')
    cy.get('.editor-wrapper .tiptap.ProseMirror[contenteditable="true"]:visible')
      .should('have.length', 1)
      .type('Stored browser follow-up')
    cy.intercept('POST', '**/conversations/*/messages').as('storeInternal')
    cy.contains('button', 'Store internally').click()
    cy.wait('@storeInternal').then(({ response }) => {
      expect(response.statusCode).to.eq(200)
      expect(response.body.data.status).to.eq('stored')
      expect(response.body.data.type).to.eq('internal')
    })
    cy.contains('Stored browser follow-up').should('be.visible')
    cy.then(() => cy.api('GET', `/api/v1/conversations/${uuid}/messages`)).then(({ body }) => {
      const messages = body.data.results.filter((message) => message.type !== 'activity')
      expect(messages).to.have.length(2)
      for (const message of messages) {
        expect(message.type).to.eq('internal')
        expect(message.status).to.eq('stored')
        expect(message.private).to.eq(false)
        expect(message.meta).not.to.have.property('to')
      }
    })
    cy.request(
      `${Cypress.expose('MAILHOG_URL') || 'http://localhost:8025'}/api/v2/messages?limit=1000`
    ).then(({ body }) => {
      const delivered = body.items.filter((message) =>
        (message.Content.Headers.Subject || []).some((subject) => subject.includes(ticketSubject))
      )
      expect(delivered, 'stored-only ticket never enters the mail sink').to.have.length(0)
    })
  })
})
