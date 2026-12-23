// What every epic has (ATH-976): a project (when its team has open
// projects), a lead who owns it, Done when, a start date and a target launch
// date. The same fields in New epic (Roadmap), New issue with Epic on and
// Make it an epic; the server refuses an epic without them.
import React, { useEffect, useRef } from 'react'
import { addDays, shortDate } from '../../lib/dates'
import type { Project } from '../../lib/types'
import { useApp } from '../../lib/app-context'
import { handoverOf } from '../../lib/roadmap'
import { ProjectMark, personName } from '../issue-bits'
import { Select } from '../Select'
import { Field, Switch } from '../ui'
import { asLetters, LettersHelp, useSuggestedLetters } from '../Letters'

export interface EpicDraft { project_id: number; assignee_id: number; done_when: string; start_date: string; launch_date: string; /** false: no user testing (ATH-975) */ user_testing?: boolean; /** the epic's ticket letters ("CH": its issues read CH-12) */ letters?: string }

/** The draft's plan fields for the API (user_testing only when switched off). */
export const planBody = (d: EpicDraft) => ({ done_when: d.done_when.trim(), start_date: d.start_date, launch_date: d.launch_date, ...(d.user_testing === false ? { user_testing: false } : {}), ...(d.letters ? { letters: d.letters } : {}) })

/** The team's open projects: an epic picks one of them. */
export function openProjects(projects: Project[], teamId: number): Project[] {
  return projects.filter(p => p.team_ids.includes(teamId) && !p.deleted_at && p.status !== 'completed' && p.status !== 'canceled')
}

/** What the draft still lacks, in the words of the server's message. */
export function epicMissing(d: EpicDraft, teamHasProjects: boolean): string[] {
  const out: string[] = []
  if (!d.project_id && teamHasProjects) out.push('a project')
  if (!d.assignee_id) out.push('a lead')
  if (!d.done_when.trim()) out.push('Done when')
  if (!d.start_date) out.push('a start date')
  if (!d.launch_date) out.push('a target launch date')
  return out
}

export const joinAnd = (xs: string[]) => xs.length < 2 ? xs.join('') : `${xs.slice(0, -1).join(', ')} and ${xs[xs.length - 1]}`

const LENGTHS: [string, number][] = [['4 weeks', 28], ['6 weeks', 42], ['9 weeks', 63], ['3 months', 91]]

/** The epic's fields as a form. people: also the project and the lead
 *  (New issue has its own chips for them). */
export function EpicFields({ teamId, value, onChange, people = true, testDays = 7, today, title }: {
  teamId: number; value: EpicDraft; onChange: (p: Partial<EpicDraft>) => void; people?: boolean; testDays?: number; today: string
  /** the epic's name: its ticket letters are suggested from it until someone types their own */
  title?: string
}) {
  const app = useApp()
  const projects = openProjects(app.projects, teamId)
  const team = app.team(teamId)
  const members = team?.members?.length ? app.people.filter(p => team.members!.some(m => m.id === p.id && m.role !== 'guest')) : app.people
  const v = value
  const bad = !!v.start_date && !!v.launch_date && v.launch_date < v.start_date
  const need = (on: boolean) => on ? 'need' : ''
  const typed = useRef(false)
  const suggested = useSuggestedLetters(team, title, title !== undefined && !typed.current)
  useEffect(() => { if (title !== undefined && !typed.current && suggested !== (v.letters || '')) onChange({ letters: suggested }) }, [suggested]) // eslint-disable-line react-hooks/exhaustive-deps
  return (
    <div className="rm-form epic-fields">
      <Field label={<>Done when <span className="req" aria-label="needed">*</span></>} help="What tells everyone it's done." className={need(!v.done_when.trim())}>
        <textarea rows={2} value={v.done_when} maxLength={2000} placeholder="e.g. Meetings are on for every workspace and nobody needs the old notes." onChange={e => onChange({ done_when: e.target.value })} />
      </Field>
      {people && <div className="two-col">
        {projects.length > 0 && <Field label={<>Project <span className="req" aria-label="needed">*</span></>} className={need(!v.project_id)}>
          <Select value={v.project_id} onChange={p => onChange({ project_id: p })} placeholder="Choose a project"
            options={[...(v.project_id ? [] : [{ value: 0, label: 'Choose a project' }]), ...projects.map(p => ({ value: p.id, label: p.name, icon: <ProjectMark icon={p.icon} color={p.color} size={14} /> }))]} />
        </Field>}
        <Field label={<>Lead <span className="req" aria-label="needed">*</span></>} help="Who owns the epic." className={need(!v.assignee_id)}>
          <Select value={v.assignee_id} onChange={p => onChange({ assignee_id: p })} searchable placeholder="Choose a lead"
            options={[...(v.assignee_id ? [] : [{ value: 0, label: 'Choose a lead' }]), ...members.map(p => ({ value: p.id, label: personName(p) }))]} />
        </Field>
      </div>}
      {title !== undefined && <Field label="Ticket letters" help={<LettersHelp team={team} letters={v.letters || ''} />}>
        <input className="letters-input" value={v.letters || ''} spellCheck={false} autoComplete="off" placeholder="e.g. CH"
          onChange={e => { typed.current = true; onChange({ letters: asLetters(e.target.value) }) }} />
      </Field>}
      <div className="two-col">
        <Field label={<>1 · Start date <span className="req" aria-label="needed">*</span></>} className={need(!v.start_date)}>
          <input type="date" value={v.start_date} max={v.launch_date || undefined} onChange={e => onChange({ start_date: e.target.value })} />
        </Field>
        <Field label={<>2 · Target launch date <span className="req" aria-label="needed">*</span></>} className={need(!v.launch_date)}>
          <input type="date" value={v.launch_date} min={v.start_date || undefined} onChange={e => onChange({ launch_date: e.target.value })} />
        </Field>
      </div>
      <div className="chips">
        {LENGTHS.map(([l, n]) => <button key={l} type="button" className="chip" onClick={() => onChange({ launch_date: addDays(v.start_date || today, n) })}>{l}</button>)}
      </div>
      <label className="row small" style={{ gap: 8 }} title="Some epics need no user testing, e.g. Clean up CI pipeline">
        <Switch size="sm" checked={v.user_testing !== false} onChange={on => onChange({ user_testing: on })} />User testing
        <span className="muted">{v.user_testing === false ? '· none: Launch follows AI testing' : `· the last ${testDays} days before the launch`}</span>
      </label>
      {v.launch_date && !bad && v.user_testing !== false && <p className="muted small">Target handover {shortDate(handoverOf(v.launch_date, testDays))}: the last {testDays} days before the launch are user testing.</p>}
      {bad && <p className="danger-text small">The target launch date is before the start date.</p>}
    </div>
  )
}
