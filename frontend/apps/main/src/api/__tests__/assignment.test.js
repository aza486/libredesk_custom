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
