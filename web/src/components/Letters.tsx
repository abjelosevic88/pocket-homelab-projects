// Ticket letters: a project can have its own short letters within a team, in
// front of its issues' numbers instead of the team key ("CH-1185", not
// "WEB-1185"). The number stays the team's, so the old identifier keeps
// opening the same issue.
import { useEffect, useRef, useState } from 'react'
import { api, V1 } from '../lib/api'
import { useApp } from '../lib/app-context'
import type { Team, TicketLetters } from '../lib/types'
import { errMsg, Field, Modal, useToast } from './ui'
import '../styles/settings-ui.css'

export const LETTERS_RE = /^[A-Z][A-Z0-9]{1,4}$/

/** What someone types, as letters: upper case, letters and digits, 5 at most. */
export const asLetters = (v: string) => v.toUpperCase().replace(/[^A-Z0-9]/g, '').slice(0, 5)

/** The letters of a project in this team ('' = none). */
export function lettersOf(team: Team | undefined, projectId: number): string {
  return (team?.letters || []).find(l => l.project_id === projectId)?.letters || ''
}

/** Free letters for a name, asked from the server as the name is typed ('' = none found). */
export function useSuggestedLetters(team: Team | undefined, name: string | undefined, on: boolean): string {
  const [got, setGot] = useState('')
  useEffect(() => {
    if (!on || !team || !team.letters || !name?.trim()) { setGot(''); return }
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
  if (!letters) return <>Empty: its issues start with {key}.</>
  if (!LETTERS_RE.test(letters)) return <>2 to 5 letters or digits, starting with a letter.</>
  return <>Its issues read <b>{letters}-12</b> instead of {key}-12. The number stays, and {key}-12 keeps opening the same issue.</>
}

/** Set, change or take away the letters of a project in the team. */
export function LettersDialog({ team, project, onClose, onSaved }: {
  team: Team; project: { id: number; name: string }; onClose: () => void; onSaved?: (list: TicketLetters[]) => void
}) {
  const app = useApp()
  const { toast } = useToast()
  const current = lettersOf(team, project.id)
  const [v, setV] = useState(current)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const typed = useRef(!!current)
  const suggested = useSuggestedLetters(team, project.name, !current)
  useEffect(() => { if (!typed.current && suggested) setV(suggested) }, [suggested])
  const ok = LETTERS_RE.test(v) && v !== current
  const save = async (letters: string) => {
    if (busy) return
    setBusy(true); setErr('')
    try {
      const r = await api.put<{ letters: TicketLetters[] }>(`${V1}/teams/${team.key}/letters`, { project_id: project.id, letters })
      await app.reload().catch(() => {})
      toast(letters ? <>Issues of <b>{project.name}</b> now start with <b>{letters}</b></> : <>Issues of <b>{project.name}</b> start with {team.key} again</>)
      onSaved?.(r.letters)
      onClose()
    } catch (e) { setErr(errMsg(e)); setBusy(false) }
  }
  return (
    <Modal title="Ticket letters" size="sm" onClose={onClose} footer={<>
      {current && <button type="button" className="btn danger-ghost" disabled={busy} onClick={() => save('')}>Remove</button>}
      <span className="grow" />
      <button type="button" className="btn" onClick={onClose}>Cancel</button>
      <button type="button" className="btn primary" disabled={busy || !ok} onClick={() => save(v)}>Save</button>
    </>}>
      <form className="stack" onSubmit={e => { e.preventDefault(); if (ok) save(v) }}>
        <p className="muted small" style={{ margin: 0 }}>Short letters for the project <b>{project.name}</b> in {team.name}. They stand in front of its issues’ numbers instead of {team.key}.</p>
        <Field label="Letters" help={err ? <span className="danger-text">{err}</span> : <LettersHelp team={team} letters={v} />}>
          <input className="letters-input" value={v} autoFocus spellCheck={false} autoComplete="off" placeholder="e.g. CH"
            onChange={e => { typed.current = true; setErr(''); setV(asLetters(e.target.value)) }} />
        </Field>
      </form>
    </Modal>
  )
}

/** The project's letters in each of its teams: a row of the project page's Properties, changed by a click like the rows around it. */
export function ProjectLetters({ project, canEdit }: { project: { id: number; name: string; team_ids: number[] }; canEdit: boolean }) {
  const app = useApp()
  const [edit, setEdit] = useState<Team | null>(null)
  const teams = project.team_ids.map(id => app.team(id)).filter((t): t is Team => !!t && !!t.letters)
  if (!teams.length) return null
  const many = teams.length > 1
  return (
    <div className={`prop-row ${many ? 'top' : ''}`}>
      <span className="prop-label">Letters</span>
      <div className="prop-letters">
        {teams.map(t => {
          const l = lettersOf(t, project.id)
          const can = canEdit && app.canEdit(t.id)
          const what = l ? `Its issues${many ? ` in ${t.name}` : ''} read ${l}-12 instead of ${t.key}-12` : `Its issues${many ? ` in ${t.name}` : ''} start with ${t.key}`
          const body = <>
            {l ? <span className="ui-key">{l}</span> : <span className="faint">{can ? 'Set letters' : t.key}</span>}
            {many && <span className="faint small ellipsis">{t.name}</span>}
          </>
          return can
            ? <button key={t.id} type="button" className="prop-val" title={`${what}. Click to change.`} onClick={() => setEdit(t)}>{body}</button>
            : <span key={t.id} className="prop-val static" title={what}>{body}</span>
        })}
      </div>
      {edit && <LettersDialog team={edit} project={project} onClose={() => setEdit(null)} />}
    </div>
  )
}
