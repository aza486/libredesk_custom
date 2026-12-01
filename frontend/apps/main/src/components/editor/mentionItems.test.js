import { expect, test } from 'vitest'
import { buildMentionSuggestions } from './mentionItems'
const employees = Array.from({ length: 32 }, (_, i) => ({
  id: i + 1,
  first_name: 'Employee',
  last_name: String(i + 1).padStart(2, '0'),
  enabled: true,
  type: 'agent'
}))
test('puts the batch action ahead of favorites and caps only individual suggestions', () => {
  const result = buildMentionSuggestions(employees, ['32'], '', 'Alle')
  expect(result).toHaveLength(26)
  expect(result[0]).toMatchObject({ id: 0, type: 'all', label: 'Alle', selected: false })
  expect(result[0].employees).toHaveLength(32)
  expect(result[1].id).toBe(32)
  expect(result[1].favorite).toBe(true)
  expect(result.slice(2).map((u) => u.id)).toEqual(Array.from({ length: 24 }, (_, i) => i + 1))
})
test('all remains available during search and never gains favorite state', () => {
  const result = buildMentionSuggestions(employees, ['0'], 'Employee 31', 'Alle')
  expect(result.map((u) => u.type)).toEqual(['all', 'agent'])
  expect(result[0].favorite).toBeUndefined()
  expect(result[1].id).toBe(31)
})
test('excludes disabled and nonemployee identities and shows no empty all action', () => {
  expect(
    buildMentionSuggestions(
      [
        { ...employees[0], enabled: false },
        { ...employees[1], type: 'ai_assistant' },
        { ...employees[2], type: 'contact' }
      ],
      [],
      '',
      'Alle'
    )
  ).toEqual([])
})
