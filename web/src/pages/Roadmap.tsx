// Roadmap: epics planned against time (ATH-942). Four views of the same epics:
// This week (launches, handovers, starts), a timeline grouped by project, a
// table and a Kanban by phase; filters live in the address so a view can be
// shared. Click an epic for its plan: Done when, progress, dates worked back
// from the target launch, and the testing flow's sign-offs. The old project
// timeline stays one switch away.
import React, { useCallback, useEffect, useMemo, useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import '../styles/projects-ui.css'
import '../styles/roadmap.css'
import { useApp, useLive } from '../lib/app-context'
import { ApiError, api, V1 } from '../lib/api'
import { addDays, addMonths, isoDay, parse, shortDate } from '../lib/dates'
import type { Issue } from '../lib/types'
import { Icon } from '../components/icons'
import { ProjectMark, PersonAvatar, personName } from '../components/issue-bits'
import { Select } from '../components/Select'
import { Field, Loading, Modal, Popover, Segmented, rectOf, useIsMobile, useToast, type Anchor } from '../components/ui'
import { EpicPlan, RoadmapData, STAGES, STAGE_COLOR, STAGE_LABEL, Stage, handoverOf, inPeriod, loadRoadmap, monthKey, quarterKey, savePlan } from '../lib/roadmap'
import ProjectTimeline from '../components/roadmap/ProjectTimeline'
import { EpicTimeline } from '../components/roadmap/EpicTimeline'
import { ThisWeek, Period, periodStart } from '../components/roadmap/ThisWeek'
import { EpicTable, SortKey, sortEpics } from '../components/roadmap/EpicTable'
import { EpicKanban, KanbanBy } from '../components/roadmap/EpicKanban'
import { EpicPlanBox } from '../components/roadmap/EpicPlanBox'

type View = 'week' | 'timeline' | 'table' | 'kanban'
const VIEW_KEY = 'pp-roadmap-view'
const MON_LONG = ['January', 'February', 'March', 'April', 'May', 'June', 'July', 'August', 'September', 'October', 'November', 'December']
const list = (v: string | null) => (v ? v.split(',').filter(Boolean) : [])

export default function Roadmap() {
  const app = useApp()
  const mobile = useIsMobile()
  const { toast } = useToast()
  const [sp, setSp] = useSearchParams()
  const today = app.boot?.today || isoDay(new Date())
  const [data, setData] = useState<RoadmapData | null>(null)
  const [unsupported, setUnsupported] = useState(false)
  const [newEpic, setNewEpic] = useState(false)
  const [dating, setDating] = useState<EpicPlan | null>(null)

  const set = (patch: Record<string, string | null>) => setSp(cur => {
    const n = new URLSearchParams(cur)
    for (const [k, v] of Object.entries(patch)) { if (v === null || v === '') n.delete(k); else n.set(k, v) }
    return n
  }, { replace: true })
  const view = (sp.get('view') as View) || (localStorage.getItem(VIEW_KEY) as View) || 'week'
  const setView = (v: View) => { localStorage.setItem(VIEW_KEY, v); set({ view: v }) }
  const show = sp.get('show') === 'projects' ? 'projects' : 'epics'
  const selected = Number(sp.get('epic') || 0)
  const select = (id: number) => set({ epic: id && id !== selected ? String(id) : null })

  const load = useCallback(() => {
    loadRoadmap().then(d => { setData(d); setUnsupported(false) }).catch(e => {
      if (e instanceof ApiError && (e.status === 404 || e.status === 405)) setUnsupported(true)
      else toast((e as Error).message, 'err')
    })
  }, []) // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(load, [load])
  useLive(load, ['issue', 'epic', 'project'])

  // filters
  const f = {
    q: sp.get('q') || '', project: list(sp.get('project')), stage: list(sp.get('stage')) as Stage[], lead: list(sp.get('lead')), team: list(sp.get('team')),
    when: sp.get('when') || '', risk: sp.get('risk') === '1', launched: sp.get('launched') !== 'hide',
  }
  const all = data?.epics || []
  const epics = useMemo(() => {
    const q = f.q.trim().toLowerCase()
    return all.filter(e => (f.launched || e.phase !== 'launched')
      && (!q || `${e.title} ${e.identifier} ${e.done_when}`.toLowerCase().includes(q))
      && (!f.project.length || f.project.includes(String(e.project_id || 0)))
      && (!f.stage.length || f.stage.includes(e.stage))
      && (!f.lead.length || f.lead.includes(String(e.assignee_id || 0)))
      && (!f.team.length || f.team.includes(String(e.team_id)))
      && (!f.when || inPeriod(e, f.when))
      && (!f.risk || !!e.risk))
  }, [all, sp]) // eslint-disable-line react-hooks/exhaustive-deps
  const hasFilters = !!(f.q || f.project.length || f.stage.length || f.lead.length || f.team.length || f.when || f.risk || !f.launched)
  const sel = all.find(e => e.id === selected) || null

  const sort = (sp.get('sort') as SortKey) || 'launch'
  const desc = sp.get('desc') === '1'
  const sortedRows = useMemo(() => sortEpics(epics, sort, desc, { project: e => app.project(e.project_id)?.name || '~', lead: e => app.person(e.assignee_id)?.name || '~' }), [epics, sort, desc, app])
  const period = (sp.get('period') as Period) || 'week'
  const from = sp.get('from') || periodStart(today, period)

  const projectOpts = [...new Set(all.map(e => e.project_id || 0))].map(id => { const p = app.project(id); return { value: String(id), label: p?.name || 'No project', color: p?.color || '#9aa0ad', count: all.filter(e => (e.project_id || 0) === id).length } }).sort((a, b) => a.label.localeCompare(b.label))
  const leadOpts = [...new Set(all.map(e => e.assignee_id || 0))].map(id => { const p = app.person(id); return { value: String(id), label: p ? personName(p) : 'No lead', avatar: p || null, count: all.filter(e => (e.assignee_id || 0) === id).length } })
  const stageOpts = STAGES.map(s => ({ value: s, label: STAGE_LABEL[s], color: STAGE_COLOR[s], count: all.filter(e => e.stage === s).length })).filter(o => o.count || f.stage.includes(o.value))
  const teamOpts = [...new Set(all.map(e => e.team_id))].map(id => ({ value: String(id), label: app.team(id)?.name || 'Team', count: all.filter(e => e.team_id === id).length }))
  const whenOpts = useMemo(() => {
    const out: { value: string; label: string }[] = [{ value: '', label: 'Any time' }]
    const y = parse(today).getFullYear(), q = Math.floor(parse(today).getMonth() / 3)
    for (let i = -1; i <= 4; i++) { const qq = q + i, yy = y + Math.floor(qq / 4), n = ((qq % 4) + 4) % 4 + 1; out.push({ value: `${yy}-Q${n}`, label: `Q${n} ${yy}` }) }
    for (let i = -2; i <= 12; i++) { const d = addMonths(isoDay(new Date(y, parse(today).getMonth(), 1)), i); out.push({ value: monthKey(d), label: `${MON_LONG[parse(d).getMonth()]} ${parse(d).getFullYear()}` }) }
    return out
  }, [today])
  const thisQ = quarterKey(today)

  const filters = (
    <div className="rm-filters" role="search">
      <span className="rm-filters-label"><Icon name="filter" size={14} />Filters</span>
      <input type="search" className="rm-search" placeholder="Search epics, Done when…" aria-label="Search epics" value={f.q} onChange={e => set({ q: e.target.value })} />
      <MultiFilter label="Project" none="All projects" plural="projects" options={projectOpts.map(o => ({ ...o, icon: <span className="rm-sq" style={{ background: o.color }} /> }))} value={f.project} onChange={v => set({ project: v.join(',') })} />
      <MultiFilter label="Phase" none="All phases" plural="phases" options={stageOpts.map(o => ({ ...o, icon: <span className="rm-dot" style={{ background: o.color }} /> }))} value={f.stage} onChange={v => set({ stage: v.join(',') })} />
      <MultiFilter label="Lead" none="Anyone" plural="leads" options={leadOpts.map(o => ({ ...o, icon: <PersonAvatar person={o.avatar} size={16} /> }))} value={f.lead} onChange={v => set({ lead: v.join(',') })} />
      {teamOpts.length > 1 && <MultiFilter label="Team" none="All teams" plural="teams" options={teamOpts} value={f.team} onChange={v => set({ team: v.join(',') })} />}
      <span className="rm-when"><span className="muted small">Launch</span>
        <Select size="sm" className="inline" label="Target launch in" value={f.when} searchable={false} onChange={v => set({ when: v })} options={whenOpts.map(o => ({ ...o, label: o.value === thisQ ? `${o.label} (this quarter)` : o.label }))} />
      </span>
      <label className="rm-check"><input type="checkbox" checked={f.risk} onChange={e => set({ risk: e.target.checked ? '1' : null })} />At risk only</label>
      <label className="rm-check"><input type="checkbox" checked={f.launched} onChange={e => set({ launched: e.target.checked ? null : 'hide' })} />Launched</label>
      {hasFilters && <button type="button" className="btn ghost sm" onClick={() => set({ q: null, project: null, stage: null, lead: null, team: null, when: null, risk: null, launched: null })}>Clear filters</button>}
    </div>
  )

  const viewSwitch = (
    <Segmented size="sm" label="View" value={view} onChange={setView} options={[
      { value: 'week', label: mobile ? 'Week' : 'This week' }, { value: 'timeline', label: 'Timeline' }, { value: 'table', label: 'Table' }, { value: 'kanban', label: 'Kanban' },
    ]} />
  )
  const canCreate = app.teams.some(t => app.canEdit(t.id))
  const showSwitch = <ShowSwitch show={show} onShow={v => set({ show: v === 'projects' ? 'projects' : null })} />
  const d = data?.today || today

  if (unsupported) return (
    <div className="full-page flex roadmap-page">
      <div className="page-head"><h1><Icon name="route" size={17} />Roadmap</h1></div>
      <div className="rm-note"><Icon name="info" size={14} />This workspace's Pocket Projects doesn't plan epics on the roadmap yet: update it to get This week, the epic timeline, the table and the Kanban. Its projects are below.</div>
      <ProjectTimeline />
    </div>
  )

  return (
    <div className="full-page flex roadmap-page">
      <div className="page-head">
        <h1><Icon name="route" size={17} />Roadmap</h1>
        <span className="spacer" />
        {viewSwitch}
        {canCreate && <button type="button" className="btn sm primary" onClick={() => setNewEpic(true)}><Icon name="plus" size={14} />{mobile ? 'Epic' : 'New epic'}</button>}
      </div>
      {!(view === 'timeline' && show === 'projects') && filters}
      <div className="rm-body">
        <div className="rm-main">
          {!data ? <Loading /> : view === 'timeline' && show === 'projects' ? <ProjectTimeline head={showSwitch} />
            : view === 'timeline' ? <EpicTimeline epics={epics} today={d} selected={selected} onSelect={select} onSetDates={setDating} onSaved={load} head={showSwitch} />
            : view === 'table' ? <EpicTable epics={sortedRows} sort={sort} desc={desc} onSort={k => set(k === sort ? { desc: desc ? null : '1' } : { sort: k, desc: null })} selected={selected} onSelect={select} onSaved={load} />
            : view === 'kanban' ? <EpicKanban epics={epics} by={(sp.get('by') as KanbanBy) || 'phase'} onBy={b => set({ by: b === 'phase' ? null : b })} selected={selected} onSelect={select} />
            : <ThisWeek epics={epics} today={d} period={period} start={from} onPeriod={p => set({ period: p === 'week' ? null : p, from: null })} onStart={x => set({ from: x === periodStart(d, period) ? null : x })} onSelect={select} />}
          {data && !all.length && <div className="rm-note"><Icon name="epic" size={14} />No epics yet. An epic is a feature made of tickets, planned with a start date and a target launch date.{canCreate && <button type="button" className="btn sm" onClick={() => setNewEpic(true)}>New epic</button>}</div>}
        </div>
        {sel && data && !mobile && <aside className="rm-panel" aria-label={`Plan of ${sel.title}`}>
          <button type="button" className="btn ghost icon-only sm rm-panel-x" aria-label="Close" onClick={() => select(0)}><Icon name="x" size={15} /></button>
          <EpicPlanBox plan={sel} today={d} header openLink onChanged={load} />
        </aside>}
      </div>
      {sel && data && mobile && <Modal title={sel.title} onClose={() => select(0)}><EpicPlanBox plan={sel} today={d} openLink onChanged={load} /></Modal>}
      {newEpic && <NewEpic onClose={() => setNewEpic(false)} onMade={id => { setNewEpic(false); load(); set({ epic: String(id) }) }} />}
      {dating && <SetDates e={dating} today={today} onClose={() => setDating(null)} onSaved={() => { setDating(null); load() }} />}
    </div>
  )
}

function ShowSwitch({ show, onShow }: { show: string; onShow: (v: string) => void }) {
  return <Segmented size="sm" label="Show" value={show} onChange={onShow} options={[{ value: 'epics', label: 'Epics', title: 'Epics from their start to their target launch' }, { value: 'projects', label: 'Projects', title: 'The old view: projects from start to target' }]} />
}

interface Opt { value: string; label: string; count?: number; icon?: React.ReactNode }
function MultiFilter({ label, none, plural, options, value, onChange }: { label: string; none: string; plural: string; options: Opt[]; value: string[]; onChange: (v: string[]) => void }) {
  const [anchor, setAnchor] = useState<Anchor | null>(null)
  const summary = !value.length ? none : value.length === 1 ? options.find(o => o.value === value[0])?.label || '1 ' + plural.replace(/s$/, '') : `${value.length} ${plural}`
  return (
    <>
      <button type="button" className={`rm-filter ${value.length ? 'on' : ''}`} aria-haspopup="true" aria-expanded={!!anchor} onClick={e => setAnchor(anchor ? null : rectOf(e.currentTarget))}>
        <span className="muted">{label}</span><span className="ellipsis">{summary}</span><Icon name="chevron-down" size={12} />
      </button>
      {anchor && <Popover anchor={anchor} onClose={() => setAnchor(null)} prefer="below" width={280} label={label}>
        <div className="rm-opts" role="group" aria-label={label}>
          {!options.length && <div className="muted small rm-opt">Nothing to pick</div>}
          {options.map(o => <label key={o.value} className="rm-opt">
            <input type="checkbox" checked={value.includes(o.value)} onChange={() => onChange(value.includes(o.value) ? value.filter(v => v !== o.value) : [...value, o.value])} />
            {o.icon}<span className="grow ellipsis">{o.label}</span>{o.count !== undefined && <span className="faint small">{o.count}</span>}
          </label>)}
          <div className="rm-opts-foot"><button type="button" className="btn ghost sm" onClick={() => onChange([])}>Select none</button><button type="button" className="btn sm" onClick={() => setAnchor(null)}>Done</button></div>
        </div>
      </Popover>}
    </>
  )
}

function NewEpic({ onClose, onMade }: { onClose: () => void; onMade: (id: number) => void }) {
  const app = useApp()
  const { toast } = useToast()
  const teams = app.teams.filter(t => app.canEdit(t.id) && !t.archived_at)
  const today = app.boot?.today || isoDay(new Date())
  const [team, setTeam] = useState<number>(teams[0]?.id || 0)
  const [title, setTitle] = useState('')
  const [project, setProject] = useState<number>(0)
  const [lead, setLead] = useState<number>(app.user?.id || 0)
  const [doneWhen, setDoneWhen] = useState('')
  const [start, setStart] = useState(today)
  const [launch, setLaunch] = useState(addDays(today, 63))
  const [busy, setBusy] = useState(false)
  const projects = app.projects.filter(p => p.team_ids.includes(team) && p.status !== 'completed' && p.status !== 'canceled')
  const bad = !!start && !!launch && launch < start
  const make = async () => {
    if (!title.trim() || bad) return
    setBusy(true)
    try {
      const is = await api.post<Issue>(`${V1}/issues`, { team_id: team, title: title.trim(), is_epic: true, project_id: project || 0, assignee_id: lead || 0, start_date: start, launch_date: launch, done_when: doneWhen.trim() })
      toast(<>Epic <b>{is.identifier}</b> is on the roadmap</>)
      app.reload().catch(() => {})
      onMade(is.id)
    } catch (e) { toast((e as Error).message, 'err'); setBusy(false) }
  }
  return (
    <Modal title="New epic" onClose={onClose} footer={<>
      <button type="button" className="btn" onClick={onClose}>Cancel</button>
      <button type="button" className="btn primary" disabled={busy || !title.trim() || bad || !team} onClick={make}>Create epic</button>
    </>}>
      <div className="rm-form">
        <Field label="Name"><input autoFocus value={title} placeholder="An outcome, e.g. Meetings launched" onChange={e => setTitle(e.target.value)} onKeyDown={e => { if (e.key === 'Enter') make() }} /></Field>
        <Field label="Done when" help="What tells everyone it's done."><textarea rows={2} value={doneWhen} placeholder="e.g. Meetings are on for every workspace and nobody needs the old notes." onChange={e => setDoneWhen(e.target.value)} /></Field>
        <div className="two-col">
          {teams.length > 1 && <Field label="Team"><Select value={team} onChange={v => { setTeam(v); setProject(0) }} options={teams.map(t => ({ value: t.id, label: t.name }))} /></Field>}
          <Field label="Project"><Select value={project} onChange={setProject} options={[{ value: 0, label: 'No project' }, ...projects.map(p => ({ value: p.id, label: p.name, icon: <ProjectMark icon={p.icon} color={p.color} size={14} /> }))]} /></Field>
          <Field label="Lead"><Select value={lead} onChange={setLead} searchable options={[{ value: 0, label: 'No lead' }, ...app.people.map(p => ({ value: p.id, label: personName(p) }))]} /></Field>
        </div>
        <div className="two-col">
          <Field label="1 · Start date"><input type="date" value={start} max={launch || undefined} onChange={e => setStart(e.target.value)} /></Field>
          <Field label="2 · Target launch date"><input type="date" value={launch} min={start || undefined} onChange={e => setLaunch(e.target.value)} /></Field>
        </div>
        {launch && !bad && <p className="muted small">Target handover {shortDate(handoverOf(launch, 7))}: the last 7 days before the launch are user testing (or the team's own testing days).</p>}
        {bad && <p className="danger-text small">The target launch date is before the start date.</p>}
      </div>
    </Modal>
  )
}

function SetDates({ e, today, onClose, onSaved }: { e: EpicPlan; today: string; onClose: () => void; onSaved: () => void }) {
  const { toast } = useToast()
  const [s, setS] = useState(e.start_date || today)
  const [t, setT] = useState(e.launch_date || addDays(e.start_date || today, 63))
  const bad = !!s && !!t && t < s
  const save = async () => {
    try { await savePlan(e.id, { start_date: s, launch_date: t }); toast(`${e.title} is on the roadmap`); onSaved() } catch (err) { toast((err as Error).message, 'err') }
  }
  return (
    <Modal title={`Dates for ${e.title}`} size="sm" onClose={onClose} footer={<>
      <button type="button" className="btn" onClick={onClose}>Cancel</button>
      <button type="button" className="btn primary" disabled={bad || !t} onClick={save}>Save</button>
    </>}>
      <div className="two-col">
        <Field label="Start date"><input type="date" value={s} onChange={ev => setS(ev.target.value)} /></Field>
        <Field label="Target launch date"><input type="date" value={t} onChange={ev => setT(ev.target.value)} /></Field>
      </div>
      <div className="chips mt-s">
        {[['4 weeks', 28], ['6 weeks', 42], ['9 weeks', 63], ['3 months', 91]].map(([l, n]) => <button key={l} type="button" className="chip" onClick={() => setT(addDays(s || today, n as number))}>{l}</button>)}
      </div>
      {!bad && t && <p className="muted small mt-s">Target handover {shortDate(handoverOf(t, e.test_days))}</p>}
      {bad && <p className="danger-text small mt-s">The target launch date is before the start date.</p>}
    </Modal>
  )
}
