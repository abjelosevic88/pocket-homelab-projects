// The Roadmap as a Kanban: one column per phase of the testing flow (or per
// project). Cards edit in place, as in Notion (ATH-967): the name, the
// project, the lead, Done when and both dates, each on the card itself; a
// click on the card's free space opens the deep dive. "+ New epic" sits under
// every column a new epic can land in (Project columns start it in that
// project). By project, a card is dragged to another project; by phase it
// moves by sign-offs only.
import React, { useEffect, useRef, useState } from 'react'
import { emitChange, useApp } from '../../lib/app-context'
import { patchIssue } from '../../lib/issues'
import { shortDate } from '../../lib/dates'
import { Icon } from '../icons'
import { PersonAvatar, ProjectMark, personName } from '../issue-bits'
import { PickerMenu, useItems } from '../pickers'
import { type Anchor, Segmented, rectOf, useToast } from '../ui'
import { EpicPlan, RISK_LABEL, STAGES, STAGE_COLOR, STAGE_LABEL, Stage, savePlan, total } from '../../lib/roadmap'
import { TicketBar } from './EpicPlanBox'

export type KanbanBy = 'phase' | 'project'

// A new epic starts in one of these (by its dates): only they offer "+ New epic".
const NEW_LANDS: Stage[] = ['no_dates', 'not_started', 'build']

export function EpicKanban({ epics, by, onBy, selected, onSelect, onSaved, onNew, head }: {
  epics: EpicPlan[]; by: KanbanBy; onBy: (b: KanbanBy) => void; selected: number; onSelect: (id: number) => void
  onSaved: () => void; onNew?: (projectId?: number) => void; head?: React.ReactNode
}) {
  const app = useApp()
  const { toast } = useToast()
  const [dragId, setDragId] = useState(0)
  const [dropKey, setDropKey] = useState('')
  const sorted = [...epics].sort((a, b) => (a.launch_date || '9999').localeCompare(b.launch_date || '9999'))
  const cols = by === 'project'
    ? [...new Set(sorted.map(e => e.project_id || 0))].map(id => { const p = app.project(id); return { key: 'p' + id, project: id, label: p?.name || 'No project', color: p?.color || '#9aa0ad', cards: sorted.filter(e => (e.project_id || 0) === id), canNew: !!id } })
    : STAGES.filter(s => (s !== 'no_dates' && s !== 'not_started') || sorted.some(e => e.stage === s)).map(s => ({ key: s, project: 0, label: STAGE_LABEL[s], color: STAGE_COLOR[s], cards: sorted.filter(e => e.stage === s), canNew: NEW_LANDS.includes(s) }))

  const changed = (e: EpicPlan) => { onSaved(); emitChange({ kind: 'epic', team_ids: [e.team_id], ids: [e.id] }) }
  // dropped on another project's column: the epic moves to that project
  const drop = async (projectId: number) => {
    const e = epics.find(x => x.id === dragId)
    setDragId(0); setDropKey('')
    if (!e || !projectId || e.project_id === projectId) return
    const p = app.project(projectId)
    if (p && !p.team_ids.includes(e.team_id)) { toast(`${p.name} isn't a project of ${e.identifier}'s team`, 'err'); return }
    try {
      await patchIssue(e.id, { project_id: projectId })
      changed(e)
      toast(<>{e.identifier} moved to <b>{p?.name}</b></>, 'ok', { label: 'Undo', run: async () => { await patchIssue(e.id, { project_id: e.project_id || 0 }); changed(e) } })
    } catch (err) { toast((err as Error).message, 'err') }
  }

  return (
    <>
      <div className="view-bar">
        {head}
        <span className="muted small">Columns</span>
        <Segmented size="sm" label="Columns" value={by} onChange={onBy} options={[{ value: 'phase', label: 'Phase' }, { value: 'project', label: 'Project' }]} />
        <span className="spacer" />
        <span className="muted small">{epics.length} epic{epics.length === 1 ? '' : 's'} · edit on the card{by === 'project' ? ', drag to another project' : ''} · click it for the deep dive</span>
      </div>
      <div className="rm-kanban">
        {cols.map(c => {
          const dropOK = by === 'project' && !!dragId && !!c.project
          return (
            <section key={c.key} className={`rm-kcol ${dropOK && dropKey === c.key ? 'drop' : ''}`} aria-label={c.label}
              onDragOver={dropOK ? ev => { ev.preventDefault(); setDropKey(c.key) } : undefined}
              onDragLeave={dropOK ? () => setDropKey(k => (k === c.key ? '' : k)) : undefined}
              onDrop={dropOK ? ev => { ev.preventDefault(); drop(c.project) } : undefined}>
              <div className="rm-kcol-head"><span className="rm-dot" style={{ background: c.color }} /><span className="ellipsis">{c.label}</span><span className="group-count">{c.cards.length}</span>
                <span className="spacer" />
                {onNew && c.canNew && <button type="button" className="btn ghost icon-only sm" aria-label={`New epic in ${c.label}`} title="New epic" onClick={() => onNew(c.project || undefined)}><Icon name="plus" size={14} /></button>}
              </div>
              {c.cards.map(e => <KanbanCard key={e.id} e={e} by={by} selected={selected === e.id} onSelect={onSelect} onChanged={() => changed(e)}
                draggable={by === 'project' && e.can_edit} onDrag={on => setDragId(on ? e.id : 0)} />)}
              {onNew && c.canNew && <button type="button" className="rm-knew" onClick={() => onNew(c.project || undefined)}><Icon name="plus" size={14} />New epic</button>}
            </section>
          )
        })}
      </div>
    </>
  )
}

type Editing = 'title' | 'done_when' | null

function KanbanCard({ e, by, selected, onSelect, onChanged, draggable, onDrag }: {
  e: EpicPlan; by: KanbanBy; selected: boolean; onSelect: (id: number) => void; onChanged: () => void; draggable: boolean; onDrag: (on: boolean) => void
}) {
  const app = useApp()
  const items = useItems()
  const { toast } = useToast()
  const [editing, setEditing] = useState<Editing>(null)
  const [text, setText] = useState('')
  const [pick, setPick] = useState<{ what: 'lead' | 'project'; at: Anchor } | null>(null)
  const [busy, setBusy] = useState(false)
  const title = useRef<HTMLInputElement>(null)
  const done = useRef<HTMLTextAreaElement>(null)
  useEffect(() => { if (editing === 'title') title.current?.select(); if (editing === 'done_when') done.current?.select() }, [editing])
  const can = e.can_edit
  const p = app.project(e.project_id), lead = app.person(e.assignee_id), t = total(e)
  const stage = { label: e.ready ? 'Ready to launch' : STAGE_LABEL[e.stage], color: STAGE_COLOR[e.stage] }

  const run = async (f: () => Promise<unknown>, ok?: string) => {
    setBusy(true)
    try { await f(); onChanged(); if (ok) toast(ok) } catch (err) { toast((err as Error).message, 'err') } finally { setBusy(false) }
  }
  const startEdit = (what: Exclude<Editing, null>) => (ev: React.MouseEvent) => {
    if (!can) return
    ev.stopPropagation()
    setText(what === 'title' ? e.title : e.done_when)
    setEditing(what)
  }
  const saveText = () => {
    const what = editing, v = text.trim()
    setEditing(null)
    if (what === 'title') { if (v && v !== e.title) run(() => patchIssue(e.id, { title: v })) }
    else if (what === 'done_when' && v !== e.done_when) {
      if (!v) { toast('An epic always says when it is done', 'err'); return }
      run(() => savePlan(e.id, { done_when: v }))
    }
  }
  const setDate = (k: 'start_date' | 'launch_date', v: string) => {
    if (v === e[k]) return
    if (!v) { toast(k === 'start_date' ? 'An epic always has a start date' : 'An epic always has a target launch date', 'err'); return }
    const other = k === 'start_date' ? e.launch_date : e.start_date
    if (other && (k === 'start_date' ? v > other : v < other)) { toast('The target launch date is before the start date', 'err'); return }
    run(() => savePlan(e.id, { [k]: v }), k === 'launch_date' ? `${e.identifier}: target launch ${shortDate(v)}` : undefined)
  }
  const stop = (ev: React.SyntheticEvent) => ev.stopPropagation()
  const keys = (ev: React.KeyboardEvent) => {
    ev.stopPropagation()
    if (ev.key === 'Escape') setEditing(null)
    if (ev.key === 'Enter' && (editing === 'title' || ev.metaKey || ev.ctrlKey)) { ev.preventDefault(); saveText() }
  }

  return (
    <div role="button" tabIndex={0} className={`rm-kcard ${e.risk ? 'risk' : ''} ${selected ? 'sel' : ''} ${busy ? 'busy' : ''}`} data-pocket-ask={`issue:${e.id}`}
      draggable={draggable && !editing} onDragStart={ev => { ev.dataTransfer.setData('text/plain', e.identifier); ev.dataTransfer.effectAllowed = 'move'; onDrag(true) }} onDragEnd={() => onDrag(false)}
      onClick={() => { if (!editing) onSelect(e.id) }} onKeyDown={ev => { if (ev.key === 'Enter' && ev.target === ev.currentTarget) onSelect(e.id) }}>
      {by === 'project'
        ? <span className="rm-wproj"><span className="rm-sq" style={{ background: stage.color }} /><span className="ellipsis">{stage.label}</span></span>
        : <button type="button" className="rm-kchip" disabled={!can} title={can ? 'Change the project' : undefined} onClick={ev => { ev.stopPropagation(); setPick({ what: 'project', at: rectOf(ev.currentTarget) }) }}>
            {p ? <ProjectMark icon={p.icon} color={p.color} size={12} /> : <Icon name="briefcase" size={12} />}<span className="ellipsis">{p?.name || 'No project'}</span>
          </button>}

      {editing === 'title'
        ? <input ref={title} className="rm-kedit title" value={text} maxLength={300} aria-label="Epic name" onClick={stop} onChange={ev => setText(ev.target.value)} onKeyDown={keys} onBlur={saveText} />
        : <span className={`rm-wname ${can ? 'editable' : ''}`} title={can ? 'Click to rename' : undefined} onClick={startEdit('title')}>{e.title}</span>}

      {editing === 'done_when'
        ? <textarea ref={done} className="rm-kedit" rows={3} value={text} maxLength={2000} aria-label="Done when" placeholder="What tells everyone it's done" onClick={stop} onChange={ev => setText(ev.target.value)} onKeyDown={keys} onBlur={saveText} />
        : <span className={`rm-kdone ${can ? 'editable' : ''} ${e.done_when ? '' : 'empty'}`} title={can ? 'Done when · click to edit' : 'Done when'} onClick={startEdit('done_when')}>
            {e.done_when ? <><b>Done when</b> {e.done_when}</> : can ? 'Add Done when…' : 'No Done when yet'}</span>}

      <TicketBar e={e} />

      <span className="rm-kdates" onClick={stop}>
        <label title="Start date"><span>Start</span><input type="date" value={e.start_date} disabled={!can || busy} max={e.launch_date || undefined} onChange={ev => setDate('start_date', ev.target.value)} /></label>
        <label title="Target launch date"><span>Launch</span><input type="date" value={e.launch_date} disabled={!can || busy} min={e.start_date || undefined} onChange={ev => setDate('launch_date', ev.target.value)} /></label>
      </span>

      <span className={`rm-ksub ${e.risk ? 'risk' : ''}`}>
        <span>{e.risk ? RISK_LABEL[e.risk] + ' · ' : ''}{e.ready && by === 'phase' ? 'Ready to launch · ' : ''}{e.done}/{t} tickets</span>
        <button type="button" className="rm-klead" disabled={!can} title={can ? `Lead: ${lead ? personName(lead) : 'nobody'} · click to change` : `Lead: ${lead ? personName(lead) : 'nobody'}`}
          onClick={ev => { ev.stopPropagation(); setPick({ what: 'lead', at: rectOf(ev.currentTarget) }) }}>
          <PersonAvatar person={lead} size={22} />{!lead && <span className="rm-klead-l">Lead</span>}
        </button>
      </span>

      {/* inside a span that keeps the picker's clicks from reaching the card (portals bubble through React) */}
      <span onClick={stop} onKeyDown={stop}>
      {pick?.what === 'lead' && <PickerMenu anchor={pick.at} items={items.people(e.team_id, false)} selected={e.assignee_id || 0} placeholder="Lead (who owns it)…"
        onPick={v => { if (v !== e.assignee_id) run(() => patchIssue(e.id, { assignee_id: v }), `${e.identifier}: lead is ${personName(app.person(v))}`) }} onClose={() => setPick(null)} />}
      {pick?.what === 'project' && <PickerMenu anchor={pick.at} items={items.projects(e.team_id, false, e.project_id)} selected={e.project_id || 0} placeholder="Move to project…"
        onPick={v => { if (v !== e.project_id) run(() => patchIssue(e.id, { project_id: v }), `${e.identifier} moved to ${app.project(v)?.name || 'the project'}`) }} onClose={() => setPick(null)} />}
      </span>
    </div>
  )
}
