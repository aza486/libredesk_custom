import { describe, test, expect } from 'vitest'
import { stripConvUUID, computeRecipientsFromMessage } from './email-recipients'

describe('stripConvUUID', () => {
  test('returns email unchanged when no plus addressing', () => {
    expect(stripConvUUID('support@example.net')).toBe('support@example.net')
  })

  test('strips valid UUID v4 from email', () => {
    expect(stripConvUUID('support+conv-13216cf7-6626-4b0d-a938-46ce65a20701@example.net')).toBe(
      'support@example.net'
    )
  })

  test('preserves non-UUID conv pattern (user email)', () => {
    expect(stripConvUUID('support+conv-21321@example.net')).toBe('support+conv-21321@example.net')
  })

  test('preserves invalid UUID format', () => {
    expect(stripConvUUID('support+conv-abc123-def456@example.net')).toBe(
      'support+conv-abc123-def456@example.net'
    )
  })

  test('keeps non-conv plus addressing unchanged', () => {
    expect(stripConvUUID('support+other@example.net')).toBe('support+other@example.net')
  })

  test('handles empty string', () => {
    expect(stripConvUUID('')).toBe('')
  })

  test('handles null/undefined', () => {
    expect(stripConvUUID(null)).toBe(null)
    expect(stripConvUUID(undefined)).toBe(undefined)
  })

  test('handles uppercase UUID v4', () => {
    expect(stripConvUUID('support+conv-13216CF7-6626-4B0D-A938-46CE65A20701@example.net')).toBe(
      'support@example.net'
    )
  })

  test('preserves UUID missing the 4 version marker', () => {
    expect(stripConvUUID('support+conv-13216cf7-6626-ab0d-a938-46ce65a20701@example.net')).toBe(
      'support+conv-13216cf7-6626-ab0d-a938-46ce65a20701@example.net'
    )
  })
})

describe('computeRecipientsFromMessage', () => {
  const inboxEmail = 'support@example.net'
  const contactEmail = 'customer@example.com'

  describe('filters inbox email variants', () => {
    test('removes exact inbox email from recipients', () => {
      const message = {
        type: 'incoming',
        meta: {
          from: ['customer@example.com'],
          to: ['support@example.net', 'other@example.net']
        }
      }
      const result = computeRecipientsFromMessage(message, contactEmail, inboxEmail)
      expect(result.cc).not.toContain('support@example.net')
      expect(result.cc).toContain('other@example.net')
    })

    test('removes UUID v4 plus-addressed variant', () => {
      const message = {
        type: 'incoming',
        meta: {
          from: ['customer@example.com'],
          to: ['support+conv-13216cf7-6626-4b0d-a938-46ce65a20701@example.net', 'other@example.net']
        }
      }
      const result = computeRecipientsFromMessage(message, contactEmail, inboxEmail)
      expect(result.cc).not.toContain(
        'support+conv-13216cf7-6626-4b0d-a938-46ce65a20701@example.net'
      )
      expect(result.cc).toContain('other@example.net')
    })

    test('keeps non-UUID conv addresses (user email preserved)', () => {
      const message = {
        type: 'incoming',
        meta: {
          from: ['customer@example.com'],
          to: ['support+conv-21321@example.net']
        }
      }
      const result = computeRecipientsFromMessage(message, contactEmail, inboxEmail)
      expect(result.cc).toContain('support+conv-21321@example.net')
    })

    test('keeps non-conv plus addresses', () => {
      const message = {
        type: 'incoming',
        meta: {
          from: ['customer@example.com'],
          to: ['support+other@example.net']
        }
      }
      const result = computeRecipientsFromMessage(message, contactEmail, inboxEmail)
      expect(result.cc).toContain('support+other@example.net')
    })

    test('preserves all emails when inboxEmail is null', () => {
      const message = {
        type: 'incoming',
        meta: {
          from: ['customer@example.com'],
          to: ['support@example.net', 'other@example.net']
        }
      }
      const result = computeRecipientsFromMessage(message, contactEmail, null)
      expect(result.cc).toContain('support@example.net')
      expect(result.cc).toContain('other@example.net')
    })

    test('preserves all emails when inboxEmail is undefined', () => {
      const message = {
        type: 'incoming',
        meta: {
          from: ['customer@example.com'],
          to: ['support@example.net', 'other@example.net']
        }
      }
      const result = computeRecipientsFromMessage(message, contactEmail, undefined)
      expect(result.cc).toContain('support@example.net')
      expect(result.cc).toContain('other@example.net')
    })
  })

  describe('incoming message handling', () => {
    test('sets from as to field for incoming', () => {
      const message = {
        type: 'incoming',
        meta: { from: ['sender@example.com'] }
      }
      const result = computeRecipientsFromMessage(message, contactEmail, inboxEmail)
      expect(result.to).toEqual(['sender@example.com'])
    })

    test('falls back to contactEmail when no from', () => {
      const message = {
        type: 'incoming',
        meta: {}
      }
      const result = computeRecipientsFromMessage(message, contactEmail, inboxEmail)
      expect(result.to).toEqual([contactEmail])
    })
  })

  describe('outgoing message handling', () => {
    test('preserves to field for outgoing', () => {
      const message = {
        type: 'outgoing',
        meta: { to: ['recipient@example.com'] }
      }
      const result = computeRecipientsFromMessage(message, contactEmail, inboxEmail)
      expect(result.to).toEqual(['recipient@example.com'])
    })
  })
})

test('uses only the server form recipient, or none when blocked', () => {
  const message = {
    type: 'incoming',
    meta: { from: ['form-sender@example.org'], cc: ['leak@example.com'], to: ['inbox@example.com'] }
  }
  expect(
    computeRecipientsFromMessage(message, 'form-sender@example.org', 'inbox@example.com', '', {
      managed: true,
      email: 'kunde@example.com'
    })
  ).toEqual({ to: ['kunde@example.com'], cc: [], bcc: [] })
  expect(
    computeRecipientsFromMessage(message, 'form-sender@example.org', 'inbox@example.com', '', {
      managed: true,
      blocked: true
    })
  ).toEqual({ to: [], cc: [], bcc: [] })
})
