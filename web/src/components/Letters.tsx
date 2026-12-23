// Ticket letters: an epic, or a project within a team, can have its own
// short letters in front of its issues' numbers instead of the team key
// ("CH-1185", not "WEB-1185"). The number stays the team's, so the old
// identifier keeps opening the same issue.
import { useEffect, useRef, useState } from 'react'
import { api, V1 } from '../lib/api'
import { useApp } from '../lib/app-context'
import type { Team, TicketLetters } from '../lib/types'
import { errMsg, Field, Modal, useToast } from './ui'
import '../styles/settings-ui.css'

export const LETTERS_RE = /^[A-Z][A-Z0-9]{1,4}$/

/** What someone types, as letters: upper case, letters and digits, 5 at most. */
export const asLetters = (v: string) => v.toUpperCase().replace(/[^A-Z0-9]/g, '').slice(0, 5)

/** The letters of an epic or of a project in this team ('' = none). */
export function lettersOf(team: Team | undefined, what: { epic_id?: number; project_id?: number }): string {
  return (team?.letters || []).find(l => (what.epic_id && l.epic_id === what.epic_id) || (what.project_id && l.project_id === what.project_id))?.letters || ''
}

/** Free letters for a name, asked from the server as the name is typed ('' = none found). */
export function useSuggestedLetters(team: Team | undefined, name: string | undefined, on: boolean): string {
  const [got, setGot] = useState('')
  useEffect(() => {
    if (!on || !team || !name?.trim()) { setGot(''); return }
    let live = true
    const t = window.setTimeout(() => {
      api.get<{ letters: string }>(`${V1}/teams/${team.key}/letters/suggest?name=${encodeURIComponent(name.trim())}`)
        .then(r => { if (live) setGot(r.letters || '') }).catch(() => {})
    }, 350)
    return () => { live = false; window.clearTimeout(t) }
  }, [team?.key, name, on]) // eslint-disable-line react-hooks/exhaustive-deps
  return got
}

/** "Its issues read CH-12 instead of WEB-12." */
export function LettersHelp({ team, letters }: { team: Team | undefined; letters: string }) {
  const key = team?.key || 'WEB'
  if (!letters) return <>Empty: its issues keep their project’s letters or {key}.</>
  if (!LETTERS_RE.test(letters)) return <>2 to 5 letters or digits, starting with a letter.</>
  return <>Its issues read <b>{letters}-12</b> instead of {key}-12. The number stays, and {key}-12 keeps opening the same issue.</>
}

/** Set, change or take away the letters of an epic or a project of the team. */
export function LettersDialog({ team, epic, project, onClose, onSaved }: {
  team: Team; epic?: { id: number; title: string }; project?: { id: number; name: string }; onClose: () => void; onSaved?: (list: TicketLetters[]) => void
}) {
  const app = useApp()
  const { toast } = useToast()
  const name = epic ? epic.title : project?.name || ''
  const current = lettersOf(team, { epic_id: epic?.id, project_id: project?.id })
  const [v, setV] = useState(current)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const typed = useRef(!!current)
  const suggested = useSuggestedLetters(team, name, !current)
  useEffect(() => { if (!typed.current && suggested) setV(suggested) }, [suggested])
  const ok = v === '' ? !!current : LETTERS_RE.test(v) && v !== current
  const save = async (letters: string) => {
    if (busy) return
    setBusy(true); setErr('')
    try {
      const r = await api.put<{ letters: TicketLetters[] }>(`${V1}/teams/${team.key}/letters`, epic ? { epic: epic.id, letters } : { project_id: project!.id, letters })
      await app.reload().catch(() => {})
      toast(letters ? <>Issues of <b>{name}</b> now start with <b>{letters}</b></> : <>Issues of <b>{name}</b> go by {team.key} again</>)
      onSaved?.(r.letters)
      onClose()
    } catch (e) { setErr(errMsg(e)); setBusy(false) }
  }
  return (
    <Modal title="Ticket letters" size="sm" onClose={onClose} footer={<>
      {current && <button type="button" className="btn danger-ghost" disabled={busy} onClick={() => save('')}>Remove</button>}
      <span className="grow" />
      <button type="button" className="btn" onClick={onClose}>Cancel</button>
      <button type="button" className="btn primary" disabled={busy || !ok || v === ''} onClick={() => save(v)}>Save</button>
    </>}>
      <form className="stack" onSubmit={e => { e.preventDefault(); if (ok && v) save(v) }}>
        <p className="muted small" style={{ margin: 0 }}>Short letters for <b>{name}</b>{project ? <> in {team.name}</> : null}. They stand in front of its issues’ numbers instead of {team.key}.</p>
        <Field label="Letters" help={err ? <span className="danger-text">{err}</span> : <LettersHelp team={team} letters={v} />}>
          <input className="letters-input" value={v} autoFocus spellCheck={false} autoComplete="off" placeholder="e.g. CH"
            onChange={e => { typed.current = true; setErr(''); setV(asLetters(e.target.value)) }} />
        </Field>
      </form>
    </Modal>
  )
}
