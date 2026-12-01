// Only individual suggestions are capped. The batch action carries the complete
// eligible snapshot and derives its state from the actual editor nodes.
export function buildMentionSuggestions(employees, favorites, query, allLabel, selectedIDs = []) {
  const q = query.toLowerCase()
  const selected = new Set(selectedIDs.map(Number))
  const eligible = employees
    .filter((u) => u.enabled && u.type === 'agent')
    .map((u) => ({
      id: u.id,
      type: 'agent',
      label: `${u.first_name} ${u.last_name}`.trim(),
      avatar_url: u.avatar_url,
      favorite: favorites.includes(String(u.id)),
      selected: selected.has(Number(u.id))
    }))
  const users = eligible
    .filter((u) => u.label.toLowerCase().includes(q))
    .sort((a, b) => Number(b.favorite) - Number(a.favorite) || a.label.localeCompare(b.label))
  return [
    ...(eligible.length
      ? [
          {
            id: 0,
            type: 'all',
            label: allLabel,
            employees: eligible,
            selected: eligible.every((u) => u.selected)
          }
        ]
      : []),
    ...users.slice(0, 25)
  ]
}

export function editorMentionIDs(editor) {
  const ids = []
  editor?.state.doc.descendants((node) => {
    if (node.type.name === 'mention' && node.attrs.type === 'agent') ids.push(Number(node.attrs.id))
  })
  return ids
}

// Retain individually editable mention nodes. Existing mentions are never
// duplicated; selecting an existing individual removes that mention.
export function applyMentionSelection({ editor, range, props }) {
  const existing = new Set(editorMentionIDs(editor))
  if (props.type === 'all') {
    const added = (props.employees || []).filter((u) => !existing.has(Number(u.id)))
    editor
      .chain()
      .focus()
      .insertContentAt(
        range,
        added.flatMap((u) => [
          {
            type: 'mention',
            attrs: { id: Number(u.id), type: 'agent', label: u.label, compact: true }
          },
          { type: 'text', text: ' ' }
        ])
      )
      .run()
    return
  }
  if (props.type === 'agent' && existing.has(Number(props.id))) {
    const tr = editor.state.tr.delete(range.from, range.to)
    const positions = []
    editor.state.doc.descendants((node, pos) => {
      if (
        node.type.name === 'mention' &&
        node.attrs.type === 'agent' &&
        Number(node.attrs.id) === Number(props.id)
      ) {
        positions.push({ pos, size: node.nodeSize })
      }
    })
    positions.reverse().forEach(({ pos, size }) => {
      const mapped = tr.mapping.map(pos)
      tr.delete(mapped, mapped + size)
    })
    editor.view.dispatch(tr)
    editor.commands.focus()
    return
  }
  // Match the existing mention command's treatment of a trailing space.
  const after = editor.view.state.selection.$to.nodeAfter
  const to = range.to + (after?.isText && after.text.startsWith(' ') ? 1 : 0)
  editor
    .chain()
    .focus()
    .insertContentAt({ from: range.from, to }, [
      { type: 'mention', attrs: { id: Number(props.id), type: props.type, label: props.label } },
      { type: 'text', text: ' ' }
    ])
    .run()
}

// Read the exact note being submitted, including restored drafts and editor
// switches. A previously selected or subsequently removed chip is not a grant.
export function mentionInputsFromHTML(html) {
  const doc = new DOMParser().parseFromString(html || '', 'text/html')
  const recipients = new Map()
  doc.querySelectorAll('span[data-type][data-id]').forEach((node) => {
    const type = node.getAttribute('data-type')
    const id = Number(node.getAttribute('data-id'))
    if (['agent', 'team', 'all'].includes(type) && Number.isSafeInteger(id) &&
      (id > 0 || (type === 'all' && id === 0))) {
      recipients.set(`${type}:${id}`, { type, id })
    }
  })
  return [...recipients.values()]
}
