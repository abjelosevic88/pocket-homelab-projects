// The "New issue" dialog: team, template, title, description, every property
// as a chip, Pocket AI to write the description, "create more", a kept draft.
// Pictures pasted before the issue exists stay in the browser (blob: URLs)
// and are uploaded to it right after it's created.
import { useEffect, useMemo, useRef, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { api, upload, V1 } from '../lib/api'
import { emitChange, useApp } from '../lib/app-context'
import { estimateLabel, fieldOn, priorityLabel } from '../lib/issues'
import { shortDate } from '../lib/dates'
import type { Attachment, Issue, Template } from '../lib/types'
import { Icon } from './icons'
import { MarkdownEditor } from './MarkdownEditor'
import { LabelPill, PersonAvatar, PriorityIcon, ProjectMark, StatusIcon, personName } from './issue-bits'
import { PickerMenu, PropertyPicker, TeamMark, useItems, type Prop } from './pickers'
import { type Anchor, Modal, Switch, rectOf, useToast } from './ui'
import { EpicFields, epicMissing, joinAnd, openProjects, planBody } from './roadmap/EpicFields'
import '../styles/roadmap.css'

export interface IssueDefaults {
  team_id?: number; state_id?: number; priority?: number; assignee_id?: number | null; label_ids?: number[]; project_id?: number | null
  milestone_id?: number | null; cycle_id?: number | null; parent_id?: number | null; parent_identifier?: string; due_date?: string; estimate?: number | null
  title?: string; description?: string
  /** Put it into an epic, or make the new issue an epic itself. */
  epic_id?: number | null; epic_identifier?: string; is_epic?: boolean
}

/** Open the dialog from anywhere. */
export function openCreateIssue(defaults: IssueDefaults = {}) { window.dispatchEvent(new CustomEvent<IssueDefaults>('pp:new-issue', { detail: defaults })) }

const DRAFT = 'pp-issue-draft'

// A held picture or file in the description: ![name](blob:…) or [name](blob:…) on its own line.
const HELD = /!?\[[^\]]*\]\((blob:[^)\s]+)\)\n?/g

const LAST_PROJECT = 'pp-last-project' // {"<team id>": project id, 0 = none}
function lastProjects(): Record<string, number> {
  try { return JSON.parse(localStorage.getItem(LAST_PROJECT) || '{}') || {} } catch { return {} }
}

export function CreateIssueModal({ defaults, onClose }: { defaults: IssueDefaults; onClose: () => void }) {
  const app = useApp()
  const navigate = useNavigate()
  const { toast } = useToast()
  const items = useItems()
  const writable = app.teams.filter(t => !t.archived_at && t.role !== 'guest')
  const firstTeam = defaults.team_id || app.settings?.default_team_id || writable[0]?.id || 0
  const saved = useMemo(() => { try { return JSON.parse(localStorage.getItem(DRAFT) || 'null') } catch { return null } }, [])
  const [teamId, setTeamId] = useState<number>(writable.some(t => t.id === firstTeam) ? firstTeam : writable[0]?.id || 0)
  const team = app.team(teamId)
  const defaultState = () => team?.default_state_id || team?.states?.find(s => s.type === 'unstarted')?.id || team?.states?.[0]?.id || 0
  const [d, setD] = useState({
    title: defaults.title ?? (saved?.title || ''), description: defaults.description ?? (saved?.description || ''),
    state_id: defaults.state_id || 0, priority: defaults.priority ?? 0, assignee_id: defaults.assignee_id ?? null,
    label_ids: defaults.label_ids || [], project_id: defaults.project_id ?? null, milestone_id: defaults.milestone_id ?? null,
    cycle_id: defaults.cycle_id ?? null, due_date: defaults.due_date || '', estimate: defaults.estimate ?? null,
    epic_id: defaults.epic_id ?? null, is_epic: !!defaults.is_epic,
  })
  // An epic's plan: every epic has Done when, a start and a target launch date (ATH-976)
  const [plan, setPlan] = useState<{ done_when: string; start_date: string; launch_date: string; user_testing?: boolean }>({ done_when: '', start_date: app.boot?.today || '', launch_date: '' })
  // The team's default assignee (Team settings → General) fills an untouched assignee
  const teamDefaultAssignee = (): number | null => {
    const v = team?.default_assignee || 'creator'
    if (v === 'none') return null
    const creator = team?.role && team.role !== 'guest' ? app.user?.id ?? null : null
    if (v === 'creator') return creator
    if (v === 'project_lead') {
      const lead = app.project(d.project_id)?.lead_id
      return lead && (!team?.members || team.members.some(m => m.id === lead && m.role !== 'guest')) ? lead : creator
    }
    const id = Number(v)
    return id > 0 && (!team?.members || team.members.some(m => m.id === id)) ? id : null
  }
  const assigneeTouched = useRef(defaults.assignee_id !== undefined)
  useEffect(() => {
    if (!assigneeTouched.current) setD(x => ({ ...x, assignee_id: teamDefaultAssignee() }))
  }, [teamId, team?.default_assignee, team?.default_assignee === 'project_lead' ? d.project_id : 0]) // eslint-disable-line react-hooks/exhaustive-deps
  // The project picked last time in this team (unless opened from a project, or picked here already)
  const projectTouched = useRef(defaults.project_id !== undefined)
  useEffect(() => {
    if (projectTouched.current) {
      // a project picked here that the new team doesn't have goes: a team only takes its own projects
      if (d.project_id && !app.project(d.project_id)?.team_ids.includes(teamId)) setD(x => ({ ...x, project_id: null, milestone_id: null }))
      return
    }
    const remembered = lastProjects()[String(teamId)]
    const p = remembered ? app.project(remembered) : undefined
    const usable = !!p && !p.deleted_at && !p.completed_at && !p.canceled_at && p.team_ids.includes(teamId)
    setD(x => ({ ...x, project_id: usable ? p!.id : null, milestone_id: null }))
  }, [teamId]) // eslint-disable-line react-hooks/exhaustive-deps
  const [templateId, setTemplateId] = useState(0)
  const [more, setMore] = useState(false)
  const [busy, setBusy] = useState(false)
  const [ai, setAi] = useState(false)
  const [prop, setProp] = useState<{ p: Prop | 'team' | 'template'; at: Anchor } | null>(null)
  const titleRef = useRef<HTMLInputElement>(null)
  // Files pasted or dropped into the description, by their blob: URL
  const held = useRef(new Map<string, File>())
  const holdFile = (f: File) => { const u = URL.createObjectURL(f); held.current.set(u, f); return u }
  useEffect(() => () => held.current.forEach((_, u) => URL.revokeObjectURL(u)), [])
  const heldIn = (text: string) => [...held.current.keys()].filter(u => text.includes(u))
  const withoutHeld = (text: string, only?: string) => text.replace(HELD, (m, u) => held.current.has(u) && (!only || u === only) ? '' : m)
  const heldLinks = (text: string) => [...text.matchAll(HELD)].filter(m => held.current.has(m[1])).map(m => m[0].trimEnd()).join('\n')
  const forget = (urls: string[]) => urls.forEach(u => { URL.revokeObjectURL(u); held.current.delete(u) })
  const stateId = d.state_id && team?.states?.some(s => s.id === d.state_id) ? d.state_id : defaultState()

  // Keep a draft of what was typed (not when prefilled from somewhere).
  useEffect(() => {
    if (defaults.title !== undefined) return
    if (d.title || d.description) localStorage.setItem(DRAFT, JSON.stringify({ title: d.title, description: withoutHeld(d.description) }))
    else localStorage.removeItem(DRAFT)
  }, [d.title, d.description, defaults.title])

  const templates = (app.boot?.templates || []).filter(t => t.team_id === teamId)
  const applyTemplate = (t: Template) => {
    setTemplateId(t.id)
    if (t.data.assignee_id != null) assigneeTouched.current = true
    setD(x => ({ ...x, title: x.title || t.title, description: x.description || t.description, state_id: t.data.state_id || x.state_id, priority: t.data.priority ?? x.priority,
      assignee_id: t.data.assignee_id ?? x.assignee_id, project_id: t.data.project_id ?? x.project_id, label_ids: t.data.label_ids?.length ? t.data.label_ids : x.label_ids, estimate: t.data.estimate ?? x.estimate }))
  }

  const submit = async () => {
    if (!d.title.trim() || !teamId || busy || epicNeeds.length || epicBad) return
    setBusy(true)
    const pending = heldIn(d.description)
    try {
      const body: Record<string, unknown> = { team_id: teamId, title: d.title.trim(), description: pending.length ? withoutHeld(d.description) : d.description, state_id: stateId, priority: d.priority,
        assignee_id: d.assignee_id || 0, label_ids: d.label_ids, project_id: d.project_id || 0, milestone_id: d.milestone_id || 0, cycle_id: d.cycle_id || 0,
        due_date: d.due_date, estimate: d.estimate }
      if (defaults.parent_id) body.parent_id = defaults.parent_id
      if (d.is_epic) Object.assign(body, { is_epic: true, ...planBody({ ...plan, project_id: 0, assignee_id: 0 }) })
      else if (d.epic_id) body.epic_id = d.epic_id
      if (templateId) body.template_id = templateId
      const is = await api.post<Issue>(`${V1}/issues`, body)
      if (pending.length) {
        try {
          let text = d.description
          for (const u of pending) {
            const a = await upload<Attachment>(`${V1}/issues/${is.id}/attachments`, 'file', held.current.get(u)!)
            text = text.split(u).join(a.url)
          }
          await api.patch(`${V1}/issues/${is.id}`, { description: text })
          forget(pending)
        } catch (e) { toast(`${is.identifier} is created, but its pictures didn’t upload: ${(e as Error).message}`, 'err') }
      }
      localStorage.removeItem(DRAFT)
      // remember the project (or none) for this team's next issue
      localStorage.setItem(LAST_PROJECT, JSON.stringify({ ...lastProjects(), [String(teamId)]: d.project_id || 0 }))
      emitChange({ kind: 'issue', team_ids: [is.team_id], ids: [is.id] })
      if (is.is_epic) app.reload().catch(() => {})
      toast(<>Created {is.is_epic ? 'epic ' : ''}<b>{is.identifier}</b></>, 'ok', { label: 'Open', run: () => navigate(`/issue/${is.identifier}`) })
      if (more) { setD(x => ({ ...x, title: '', description: '' })); setPlan(x => ({ ...x, done_when: '' })); setTemplateId(0); titleRef.current?.focus() } else onClose()
    } catch (e) { toast((e as Error).message, 'err') } finally { setBusy(false) }
  }

  const writeWithAI = async () => {
    if (!d.title.trim()) { toast('Write a title first', 'err'); return }
    setAi(true)
    try {
      const r = await api.post<{ description: string }>(`${V1}/ai/describe`, { title: d.title, description: withoutHeld(d.description), team_id: teamId, project_id: d.project_id || 0 })
      setD(x => { const pics = heldLinks(x.description); return { ...x, description: r.description + (pics ? '\n\n' + pics + '\n' : '') } })
    } catch (e) { toast((e as Error).message, 'err') } finally { setAi(false) }
  }

  const draftIssue = { team_id: teamId, state_id: stateId, priority: d.priority, assignee_id: d.assignee_id, label_ids: d.label_ids, project_id: d.project_id, milestone_id: d.milestone_id, cycle_id: d.cycle_id, estimate: d.estimate, due_date: d.due_date, epic_id: d.epic_id }
  const epic = app.epic(d.epic_id)
  const noun = d.is_epic ? 'epic' : 'issue'
  const open = (p: Prop | 'team' | 'template') => (e: React.MouseEvent) => setProp({ p, at: rectOf(e.currentTarget) })
  const state = app.state(stateId)
  const project = app.project(d.project_id)
  const cycle = app.cycle(d.cycle_id)
  const epicNeeds = d.is_epic ? epicMissing({ ...plan, project_id: d.project_id || 0, assignee_id: d.assignee_id || 0 }, openProjects(app.projects, teamId).length > 0) : []
  const epicBad = d.is_epic && !!plan.start_date && !!plan.launch_date && plan.launch_date < plan.start_date
  const needChip = (missing: boolean) => d.is_epic && missing ? ' need' : ''

  if (!writable.length) return (
    <Modal title="New issue" onClose={onClose} size="sm">
      <p className="confirm-msg">You are not a member of any team yet. Create a team first — issues always belong to a team.</p>
      <div className="form-actions"><button className="btn primary" onClick={() => { onClose(); navigate('/teams/new') }}>Create a team</button></div>
    </Modal>
  )

  return (
    <Modal onClose={onClose} size="lg" className="create-issue" bare>
      <div className="ci-head">
        <button type="button" className="chip team-chip" onClick={open('team')}><TeamMark team={team} />{team?.key}</button>
        <Icon name="chevron-right" size={13} className="faint" />
        <span className="ci-crumb">{defaults.parent_identifier ? <>Sub-issue of <b>{defaults.parent_identifier}</b></> : d.is_epic ? 'New epic' : epic && defaults.epic_id ? <>In epic <b>{epic.identifier}</b></> : 'New issue'}</span>
        {templates.length > 0 && <button type="button" className="chip" onClick={open('template')}><Icon name="file-text" size={13} />{templates.find(t => t.id === templateId)?.name || 'Template'}</button>}
        <span className="spacer" />
        <button type="button" className="btn ghost icon-only sm" onClick={onClose} aria-label="Close"><Icon name="x" size={16} /></button>
      </div>
      <div className="ci-body">
        <input ref={titleRef} className="ci-title bare" placeholder={d.is_epic ? 'Epic title, e.g. New onboarding' : 'Issue title'} value={d.title} autoFocus onChange={e => setD(x => ({ ...x, title: e.target.value }))}
          onKeyDown={e => { if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) { e.preventDefault(); submit() } }} />
        <MarkdownEditor value={d.description} onChange={v => setD(x => ({ ...x, description: v }))} onSubmit={submit} placeholder="Add a description… (Markdown, @ to mention, paste images)" teamId={teamId} holdFile={holdFile} minRows={4} bare />
        {heldIn(d.description).length > 0 && <div className="ci-pics">
          {heldIn(d.description).map(u => { const f = held.current.get(u)!; return (
            <span key={u} className="ci-pic" title={`${f.name || 'image'} — uploads when you create the issue`}>
              {f.type.startsWith('image/') ? <img src={u} alt={f.name} /> : <span className="ci-file"><Icon name="file-text" size={14} /><span className="ellipsis">{f.name}</span></span>}
              <button type="button" className="ci-pic-x" aria-label={`Remove ${f.name || 'picture'}`} onClick={() => { const text = withoutHeld(d.description, u); forget([u]); setD(x => ({ ...x, description: text })) }}><Icon name="x" size={11} /></button>
            </span>) })}
        </div>}
      </div>
      <div className="ci-props">
        <button type="button" className="chip" onClick={open('state')}><StatusIcon state={state} />{state?.name || 'Status'}</button>
        {fieldOn(team, 'priority') && <button type="button" className="chip" onClick={open('priority')}><PriorityIcon priority={d.priority} />{d.priority ? priorityLabel(d.priority) : 'Priority'}</button>}
        <button type="button" className={`chip${needChip(!d.assignee_id)}`} title={d.is_epic ? 'The epic’s lead: who owns it' : undefined} onClick={open('assignee')}><PersonAvatar person={app.person(d.assignee_id)} size={16} />{d.assignee_id ? personName(app.person(d.assignee_id)) : d.is_epic ? 'Lead *' : 'Assignee'}</button>
        {fieldOn(team, 'labels') && <button type="button" className="chip" onClick={open('labels')}>{d.label_ids.length ? d.label_ids.map(id => { const l = app.label(id); return l ? <LabelPill key={id} name={l.name} color={l.color} /> : null }) : <><Icon name="tag" size={13} />Labels</>}</button>}
        {!d.is_epic && app.epics.some(e => e.team_id === teamId) && <button type="button" className="chip" title={epic?.title} onClick={open('epic')}><Icon name="epic" size={12} className={epic ? 'epic-mark' : ''} /><span className="ellipsis">{epic ? epic.title : 'Epic'}</span></button>}
        <button type="button" className={`chip${needChip(!d.project_id && openProjects(app.projects, teamId).length > 0)}`} onClick={open('project')}>{project ? <><ProjectMark icon={project.icon} color={project.color} size={13} />{project.name}</> : <><Icon name="briefcase" size={13} />{d.is_epic && openProjects(app.projects, teamId).length > 0 ? 'Project *' : 'Project'}</>}</button>
        {project && fieldOn(team, 'milestone') && <button type="button" className="chip" onClick={open('milestone')}><Icon name="diamond" size={12} />{app.milestone(d.milestone_id)?.name || 'Milestone'}</button>}
        {fieldOn(team, 'cycle') && <button type="button" className="chip" onClick={open('cycle')}><Icon name="cycle" size={13} />{cycle ? cycle.name || `Cycle ${cycle.number}` : 'Cycle'}</button>}
        {fieldOn(team, 'estimate') && <button type="button" className="chip" onClick={open('estimate')}><Icon name="triangle" size={12} />{d.estimate !== null ? estimateLabel(team?.estimate_scale, d.estimate) : 'Estimate'}</button>}
        {fieldOn(team, 'due') && <button type="button" className="chip" onClick={open('due')}><Icon name="calendar" size={13} />{d.due_date ? shortDate(d.due_date) : 'Due date'}</button>}
      </div>
      {d.is_epic && <div className="ci-epic">
        <div className="ci-epic-cap">Every epic has a project, a lead, Done when and two dates</div>
        <EpicFields teamId={teamId} people={false} today={app.boot?.today || ''} value={{ ...plan, project_id: d.project_id || 0, assignee_id: d.assignee_id || 0 }} onChange={p => setPlan(x => ({ ...x, ...p }))} />
      </div>}
      <div className="ci-foot">
        <button type="button" className="btn ghost sm" onClick={writeWithAI} disabled={ai} title="Pocket AI writes a description with acceptance criteria"><Icon name="sparkles" size={14} />{ai ? 'Writing…' : 'Write with AI'}</button>
        <span className="spacer" />
        {epicNeeds.length > 0 && <span className="epic-need">Still needed: {joinAnd(epicNeeds)}</span>}
        {!defaults.parent_id && <label className="row small muted" style={{ gap: 8 }} title="An epic holds other issues of the team: one bigger piece of work"><Switch checked={d.is_epic} onChange={v => setD(x => ({ ...x, is_epic: v }))} size="sm" />Epic</label>}
        <label className="row small muted" style={{ gap: 8 }}><Switch checked={more} onChange={setMore} size="sm" />Create more</label>
        <button type="button" className="btn primary" disabled={!d.title.trim() || busy || epicNeeds.length > 0 || epicBad} onClick={submit}>{busy ? 'Creating…' : `Create ${noun}`}<kbd className="kbd-on-primary">⌘↵</kbd></button>
      </div>
      {prop?.p === 'team' && <PickerMenu anchor={prop.at} items={items.teams()} selected={teamId} onPick={v => { setTeamId(v); setD(x => ({ ...x, state_id: 0, label_ids: [], cycle_id: null, epic_id: null })); setTemplateId(0) }} onClose={() => setProp(null)} />}
      {prop?.p === 'template' && <PickerMenu anchor={prop.at} items={templates.map(t => ({ value: t.id, label: t.name, icon: <Icon name="file-text" size={13} />, hint: t.recur ? 'repeats' : undefined }))} selected={templateId}
        onPick={v => { const t = templates.find(x => x.id === v); if (t) applyTemplate(t) }} onClose={() => setProp(null)} />}
      {prop && prop.p !== 'team' && prop.p !== 'template' && <PropertyPicker prop={prop.p} issue={draftIssue} anchor={prop.at} onClose={() => setProp(null)}
        onPatch={p => setD(x => {
          if ('assignee_id' in p) assigneeTouched.current = true
          const n = { ...x, ...p } as typeof x & Record<string, unknown>
          for (const k of ['assignee_id', 'project_id', 'milestone_id', 'cycle_id', 'epic_id'] as const) if (n[k] === 0) (n as Record<string, unknown>)[k] = null
          if ('project_id' in p) { n.milestone_id = null; projectTouched.current = true }
          return n
        })} />}
    </Modal>
  )
}
