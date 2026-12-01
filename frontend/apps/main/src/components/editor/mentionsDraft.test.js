// @vitest-environment jsdom
import { expect, test } from 'vitest'
import { Editor } from '@tiptap/vue-3'
import { buildConversationExtensions } from './editorExtensions'
import { applyMentionSelection, editorMentionIDs, buildMentionSuggestions, mentionInputsFromHTML } from './mentionItems'

const employees = Array.from({ length: 32 }, (_, i) => ({
  id: i + 300,
  label: `Employee ${i + 1}`,
  type: 'agent'
}))
const createEditor = (content) =>
  new Editor({ extensions: buildConversationExtensions({ getPlaceholder: () => '' }), content })

test('batch inserts more than 25 individually removable compact mentions, preserves existing mentions and restores draft HTML', () => {
  const editor = createEditor('<p></p>')
  editor.commands.insertContent({
    type: 'mention',
    attrs: { id: 300, type: 'agent', label: 'Employee 1' }
  })
  applyMentionSelection({
    editor,
    range: { from: editor.state.doc.content.size - 1, to: editor.state.doc.content.size - 1 },
    props: { type: 'all', employees }
  })
  expect(editorMentionIDs(editor)).toHaveLength(32)
  expect(new Set(editorMentionIDs(editor)).size).toBe(32)
  const html = editor.getHTML()
  editor.destroy()
  const restored = createEditor(html)
  expect(editorMentionIDs(restored)).toEqual(employees.map((u) => u.id))
  expect(restored.getHTML().match(/data-compact="true"/g)).toHaveLength(31)
  // The ordinary editor selection can remove any one of the batch recipients.
  const end = restored.state.doc.content.size - 1
  applyMentionSelection({
    editor: restored,
    range: { from: end, to: end },
    props: { type: 'agent', id: 310, label: 'Employee 11' }
  })
  expect(editorMentionIDs(restored)).toHaveLength(31)
  expect(editorMentionIDs(restored)).not.toContain(310)
  restored.destroy()
})
test('all selection state follows actual nodes after individual deletion and search does not narrow the batch scope', () => {
  const rows = employees.map((u) => ({
    ...u,
    enabled: true,
    first_name: 'Employee',
    last_name: String(u.id)
  }))
  const full = buildMentionSuggestions(
    rows,
    [],
    'Employee 300',
    'All',
    employees.map((u) => u.id)
  )
  expect(full[0].selected).toBe(true)
  expect(full[0].employees).toHaveLength(32)
  const partial = buildMentionSuggestions(
    rows,
    [],
    'Employee 300',
    'All',
    employees.slice(1).map((u) => u.id)
  )
  expect(partial[0].selected).toBe(false)
  expect(partial[1].selected).toBe(false)
})

test('submitted recipients come only from the saved note after removing individual chips', () => {
  const editor = createEditor('<p></p>')
  applyMentionSelection({ editor, range: { from: 1, to: 1 },
    props: { type: 'all', employees: employees.slice(0, 26) } })
  const savedDraft = editor.getHTML()
  expect(mentionInputsFromHTML(savedDraft)).toHaveLength(26)
  const end = editor.state.doc.content.size - 1
  applyMentionSelection({ editor, range: { from: end, to: end },
    props: { type: 'agent', id: 310, label: 'Employee 11' } })
  expect(mentionInputsFromHTML(editor.getHTML())).toHaveLength(25)
  expect(mentionInputsFromHTML(editor.getHTML()).some((u) => u.id === 310)).toBe(false)
  expect(mentionInputsFromHTML('<p>@Employee 11 (plain text)</p>')).toEqual([])
  editor.destroy()
})
