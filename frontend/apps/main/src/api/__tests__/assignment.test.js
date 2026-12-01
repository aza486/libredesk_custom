import { expect, test, vi } from 'vitest'
const mocks = vi.hoisted(() => ({
  put: vi.fn(),
  interceptors: { response: { use: vi.fn() }, request: { use: vi.fn() } }
}))
vi.mock('axios', () => ({ default: { create: () => mocks } }))
import api from '../index'

test('sends the complete selection and baseline for atomic conflict detection and undo', () => {
  api.setUserAssignees('ticket', [101, 102], [101])
  expect(mocks.put).toHaveBeenLastCalledWith('/api/v1/conversations/ticket/assignees/users', {
    assignee_ids: [101, 102],
    previous_assignee_ids: [101]
  })
  api.setUserAssignees('ticket', [101], [101, 102])
  expect(mocks.put).toHaveBeenLastCalledWith('/api/v1/conversations/ticket/assignees/users', {
    assignee_ids: [101],
    previous_assignee_ids: [101, 102]
  })
})

test('submits 30 employees as one bulk request with the original baseline', () => {
  mocks.put.mockClear()
  const ids = Array.from({ length:30 }, (_, i) => i+101)
  api.setUserAssignees('ticket', ids, [101], true)
  expect(mocks.put).toHaveBeenCalledTimes(1)
  expect(mocks.put).toHaveBeenCalledWith('/api/v1/conversations/ticket/assignees/users', {
    assignee_ids:ids, previous_assignee_ids:[101], bulk_selection:true
  })
})
