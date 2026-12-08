// A sticky note on an issue: a line or two only you see ("waiting on Ognjen's
// review", "setup done, live tests next"). It sits on top of the issue and
// stays in view while you scroll; its colour also shows on the issue's tab, so
// switching between issues tells you at a glance where each one stands.
import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import { api, V1 } from '../../lib/api'
import { ago } from '../../lib/format'
import type { IssueDetail, Sticky, StickyColor } from '../../lib/types'
import { Icon } from '../icons'
import { useToast } from '../ui'

export const STICKY_COLORS: { key: StickyColor; label: string }[] = [
  { key: 'yellow', label: 'Note' },
  { key: 'green', label: 'Going well' },
  { key: 'blue', label: 'Waiting' },
  { key: 'red', label: 'Blocked' },
  { key: 'gray', label: 'Parked' },
]

export function StickyNote({ issue, editing, setEditing, onSaved }: {
  issue: IssueDetail; editing: boolean; setEditing: (on: boolean) => void; onSaved: (s: Sticky | null) => void
}) {
  const { toast } = useToast()
  const st = issue.sticky || null
  const [body, setBody] = useState(st?.body || '')
  const [color, setColor] = useState<StickyColor>(st?.color || 'yellow')
  const area = useRef<HTMLTextAreaElement>(null)
  const saving = useRef(false)
  const done = useRef(false) // Enter or Esc already closed it: the blur that follows does nothing
  useEffect(() => { if (!editing) { setBody(st?.body || ''); setColor(st?.color || 'yellow') } }, [st?.body, st?.color, editing])
  useEffect(() => { if (editing) { done.current = false; const el = area.current; el?.focus(); el?.setSelectionRange(el.value.length, el.value.length) } }, [editing])
  useLayoutEffect(() => { const el = area.current; if (el) { el.style.height = 'auto'; el.style.height = el.scrollHeight + 'px' } }, [body, editing])

  const save = async (text: string, c: StickyColor) => {
    if (saving.current) return
    const t = text.trim()
    if (t === (st?.body || '') && (!t || c === st?.color)) { setEditing(false); return }
    saving.current = true
    try {
      const r = await api.put<{ sticky: Sticky | null }>(`${V1}/issues/${issue.id}/sticky`, { body: t, color: c })
      onSaved(r.sticky)
      setEditing(false)
      if (!t && st) toast('Sticky note removed', 'ok', { label: 'Undo', run: () => { api.put<{ sticky: Sticky | null }>(`${V1}/issues/${issue.id}/sticky`, { body: st.body, color: st.color }).then(x => onSaved(x.sticky)).catch(() => {}) } })
    } catch (e) { toast((e as Error).message, 'err') } finally { saving.current = false }
  }
  const pick = (c: StickyColor) => { setColor(c); if (!editing && st) save(st.body, c) }

  if (!st && !editing) return null
  const swatches = (
    <div className="sticky-colors" role="radiogroup" aria-label="Colour">
      {STICKY_COLORS.map(c => <button key={c.key} type="button" role="radio" aria-checked={color === c.key} className={`sticky-swatch c-${c.key} ${color === c.key ? 'on' : ''}`}
        title={c.label} aria-label={c.label} onMouseDown={e => e.preventDefault()} onClick={e => { e.stopPropagation(); pick(c.key) }} />)}
    </div>
  )
  return (
    <div className={`sticky-note c-${color} ${editing ? 'editing' : ''}`} role="note" aria-label="Your sticky note"
      onClick={() => { if (!editing && !window.getSelection()?.toString()) setEditing(true) }}>
      <div className="sticky-head">
        <Icon name="pin" size={12} /><span>{STICKY_COLORS.find(c => c.key === color)?.label} · only you</span>
        {st && !editing && <span className="faint">· {ago(st.updated_at)}</span>}
        <span style={{ flex: 1 }} />
        {swatches}
        {st && <button type="button" className="sticky-x" title="Remove the note" aria-label="Remove the note" onMouseDown={e => e.preventDefault()} onClick={e => { e.stopPropagation(); save('', color) }}><Icon name="x" size={12} /></button>}
      </div>
      {editing
        ? <textarea ref={area} className="sticky-text" rows={1} value={body} maxLength={2000} placeholder="Where does this stand? (e.g. waiting on review, step 3 of 5 done)" aria-label="Sticky note"
            onChange={e => setBody(e.target.value)}
            onBlur={() => { if (!done.current) save(body, color) }}
            onKeyDown={e => {
              if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) { e.preventDefault(); done.current = true; save(body, color) }
              if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); done.current = true; setBody(st?.body || ''); setColor(st?.color || 'yellow'); setEditing(false) }
            }} />
        : <div className="sticky-text">{st!.body}</div>}
      {editing && <div className="sticky-hint faint">↵ save · ⇧↵ new line · Esc cancel{st ? ' · empty it to remove' : ''}</div>}
    </div>
  )
}
