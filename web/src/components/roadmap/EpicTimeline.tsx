// The Roadmap's timeline of epics, grouped under their projects: one bar per
// epic from its start to its target launch: the build & AI testing part (filled
// as its tickets get done) and the striped user testing week (handover →
// launch), a diamond at the handover and a flag with the launch date after the
// bar. Drag a bar to move it, its ends to change the start or the
// launch; Undo puts it back.
import React, { useLayoutEffect, useMemo, useRef, useState } from 'react'
import { useApp } from '../../lib/app-context'
import { addDays, addMonths, diffDays, isoDay, parse, shortDate } from '../../lib/dates'
import { Icon } from '../icons'
import { PersonAvatar, ProjectMark } from '../issue-bits'
import { TeamMark } from '../pickers'
import { Select } from '../Select'
import { Segmented, useIsMobile, useToast } from '../ui'
import { startDrag } from '../project/drag'
import { EpicPlan, STAGE_COLOR, STAGE_LABEL, STAGES, handoverOf, pct, savePlan, total } from '../../lib/roadmap'
import { PhaseChip } from './EpicPlanBox'

type Zoom = 'weeks' | 'months' | 'quarters'
export type EpicGroup = 'project' | 'team' | 'lead' | 'phase' | 'none'
const PX: Record<Zoom, number> = { weeks: 22, months: 4.6, quarters: 1.8 }
const MON = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec']
const PREFS = 'pp-roadmap-epics'

interface Span { start: string; end: string }
interface Drag { id: number; mode: 'move' | 'start' | 'end'; span: Span }

/** Where an epic's bar runs: start (else the handover) → target launch. */
function spanOf(e: EpicPlan): Span | null {
  if (!e.launch_date) return null
  return { start: e.start_date || handoverOf(e.launch_date, e.test_days), end: e.launch_date }
}

function alignStart(day: string, zoom: Zoom): string {
  const d = parse(day)
  if (zoom === 'weeks') return addDays(day, -((d.getDay() + 6) % 7))
  if (zoom === 'months') return isoDay(new Date(d.getFullYear(), d.getMonth(), 1))
  return isoDay(new Date(d.getFullYear(), Math.floor(d.getMonth() / 3) * 3, 1))
}

export function EpicTimeline({ epics, today, selected, onSelect, onSetDates, onSaved, head }: {
  epics: EpicPlan[]; today: string; selected: number; onSelect: (id: number) => void; onSetDates: (e: EpicPlan) => void; onSaved: () => void; head?: React.ReactNode
}) {
  const app = useApp()
  const mobile = useIsMobile()
  const { toast } = useToast()
  const [prefs, setPrefsRaw] = useState<{ zoom: Zoom; group: EpicGroup }>(() => ({ zoom: 'months', group: 'project', ...JSON.parse(localStorage.getItem(PREFS) || '{}') }))
  const setPrefs = (p: Partial<typeof prefs>) => setPrefsRaw(cur => { const n = { ...cur, ...p }; localStorage.setItem(PREFS, JSON.stringify(n)); return n })
  const [closed, setClosed] = useState<Set<string>>(() => new Set(JSON.parse(localStorage.getItem(PREFS + '-closed') || '[]')))
  const toggle = (k: string) => setClosed(cur => { const n = new Set(cur); if (n.has(k)) n.delete(k); else n.add(k); localStorage.setItem(PREFS + '-closed', JSON.stringify([...n])); return n })
  const [drag, setDrag] = useState<Drag | null>(null)
  const [over, setOver] = useState<Record<number, Span>>({})
  const scroller = useRef<HTMLDivElement>(null)
  const px = PX[prefs.zoom]
  const NAMEW = mobile ? 150 : 300
  const ROWH = mobile ? 48 : 44

  const dated = epics.filter(e => spanOf(e))
  const span = (e: EpicPlan): Span => (drag?.id === e.id ? drag.span : over[e.id] || spanOf(e)!)

  const range = useMemo(() => {
    let lo = today, hi = today
    for (const e of dated) { const s = spanOf(e)!; if (s.start < lo) lo = s.start; if (s.end > hi) hi = s.end }
    const ahead = prefs.zoom === 'weeks' ? 70 : prefs.zoom === 'months' ? 200 : 420
    lo = alignStart(addDays(lo, prefs.zoom === 'weeks' ? -14 : -30), prefs.zoom)
    hi = addDays(hi > addDays(today, ahead) ? hi : addDays(today, ahead), prefs.zoom === 'weeks' ? 21 : 75)
    return { from: lo, days: diffDays(hi, lo) + 1 }
  }, [dated, today, prefs.zoom]) // eslint-disable-line react-hooks/exhaustive-deps
  const X = (day: string) => diffDays(day, range.from) * px
  const W = range.days * px

  const ticks = useMemo(() => {
    const upper: { x: number; label: string }[] = [], lower: { x: number; label: string; strong?: boolean }[] = []
    const end = addDays(range.from, range.days)
    if (prefs.zoom === 'weeks') {
      for (let d = range.from; d < end; d = addDays(d, 7)) lower.push({ x: X(d), label: String(parse(d).getDate()) })
      for (let d = isoDay(new Date(parse(range.from).getFullYear(), parse(range.from).getMonth(), 1)); d < end; d = addMonths(d, 1)) { const dd = parse(d); upper.push({ x: Math.max(0, X(d)), label: `${MON[dd.getMonth()]} ${dd.getFullYear()}` }) }
    } else if (prefs.zoom === 'months') {
      for (let d = range.from; d < end; d = addMonths(d, 1)) { const dd = parse(d); lower.push({ x: X(d), label: MON[dd.getMonth()], strong: dd.getMonth() === 0 }) }
      for (let y = parse(range.from).getFullYear(); isoDay(new Date(y, 0, 1)) < end; y++) upper.push({ x: Math.max(0, X(isoDay(new Date(y, 0, 1)))), label: String(y) })
    } else {
      for (let d = range.from; d < end; d = addMonths(d, 3)) { const dd = parse(d); lower.push({ x: X(d), label: `Q${Math.floor(dd.getMonth() / 3) + 1}`, strong: dd.getMonth() === 0 }) }
      for (let y = parse(range.from).getFullYear(); isoDay(new Date(y, 0, 1)) < end; y++) upper.push({ x: Math.max(0, X(isoDay(new Date(y, 0, 1)))), label: String(y) })
    }
    return { upper, lower }
  }, [range, prefs.zoom]) // eslint-disable-line react-hooks/exhaustive-deps

  const groups = useMemo(() => {
    const sorted = [...dated].sort((a, b) => spanOf(a)!.start.localeCompare(spanOf(b)!.start) || a.title.localeCompare(b.title))
    switch (prefs.group) {
      case 'project': {
        const ids = [...new Set(sorted.map(e => e.project_id || 0))]
        return ids.map(id => { const p = app.project(id); return { key: 'p' + id, label: p?.name || 'No project', icon: p ? <ProjectMark icon={p.icon} color={p.color} size={15} /> : <Icon name="box" size={14} />, items: sorted.filter(e => (e.project_id || 0) === id) } })
          .sort((a, b) => (a.key === 'p0' ? 1 : b.key === 'p0' ? -1 : a.label.localeCompare(b.label)))
      }
      case 'team': return [...new Set(sorted.map(e => e.team_id))].map(id => ({ key: 't' + id, label: app.team(id)?.name || 'Team', icon: <TeamMark team={app.team(id)} size={15} />, items: sorted.filter(e => e.team_id === id) }))
      case 'lead': return [...new Set(sorted.map(e => e.assignee_id || 0))].map(id => ({ key: 'l' + id, label: app.person(id)?.name || 'No lead', icon: <PersonAvatar person={app.person(id)} size={16} />, items: sorted.filter(e => (e.assignee_id || 0) === id) }))
      case 'phase': return STAGES.map(s => ({ key: s, label: STAGE_LABEL[s], icon: <span className="rm-dot" style={{ background: STAGE_COLOR[s] }} />, items: sorted.filter(e => e.stage === s) })).filter(g => g.items.length)
      default: return [{ key: 'all', label: '', icon: null, items: sorted }]
    }
  }, [dated, prefs.group, app]) // eslint-disable-line react-hooks/exhaustive-deps

  const scrollToToday = (smooth = false) => { const el = scroller.current; if (el) el.scrollTo({ left: Math.max(0, X(today) - (el.clientWidth - NAMEW) / 3), behavior: smooth ? 'smooth' : 'auto' }) }
  useLayoutEffect(() => { scrollToToday() }, [prefs.zoom, range.from]) // eslint-disable-line react-hooks/exhaustive-deps

  const save = async (e: EpicPlan, s: Span) => {
    const body: { start_date?: string; launch_date?: string } = {}
    if (e.start_date && s.start !== e.start_date) body.start_date = s.start
    if (!e.start_date && s.start !== spanOf(e)!.start) body.start_date = s.start
    if (s.end !== e.launch_date) body.launch_date = s.end
    if (!Object.keys(body).length) return
    setOver(o => ({ ...o, [e.id]: s }))
    try {
      await savePlan(e.id, body)
      onSaved()
      const before = { start_date: e.start_date, launch_date: e.launch_date }
      toast(<>{e.identifier}: {shortDate(s.start)} → launch {shortDate(s.end)}{e.user_testing !== false && <> · handover {shortDate(handoverOf(s.end, e.test_days))}</>}</>, 'ok', { label: 'Undo', duration: 6000, run: async () => { setOver(o => { const n = { ...o }; delete n[e.id]; return n }); await savePlan(e.id, before); onSaved() } })
    } catch (err) { toast((err as Error).message, 'err') }
    setOver(o => { const n = { ...o }; delete n[e.id]; return n })
  }

  const down = (e: EpicPlan, mode: Drag['mode']) => (ev: React.PointerEvent) => {
    if (!e.can_edit) return
    ev.stopPropagation()
    const orig = span(e)
    let cur = orig
    startDrag(ev, {
      onStart: () => setDrag({ id: e.id, mode, span: orig }),
      onMove: m => {
        const d = Math.round(m.dx / px)
        let next: Span
        if (mode === 'move') next = { start: addDays(orig.start, d), end: addDays(orig.end, d) }
        else if (mode === 'start') { const s = addDays(orig.start, d); next = { start: s > orig.end ? orig.end : s, end: orig.end } }
        else { const t = addDays(orig.end, d); next = { start: orig.start, end: t < orig.start ? orig.start : t } }
        cur = next
        setDrag({ id: e.id, mode, span: next })
        const sc = scroller.current
        if (sc) { const b = sc.getBoundingClientRect(); if (m.x > b.right - 36) sc.scrollLeft += 14; else if (m.x < b.left + NAMEW + 24) sc.scrollLeft -= 14 }
      },
      onEnd: (_m, moved) => { setDrag(null); if (moved) save(e, cur); else onSelect(e.id) },
      onCancel: () => setDrag(null),
    })
  }

  let rowIndex = 0
  return (
    <>
      <div className="view-bar">
        {head}
        <button type="button" className="btn sm" onClick={() => scrollToToday(true)}>Today</button>
        <Segmented size="sm" label="Zoom" value={prefs.zoom} onChange={z => setPrefs({ zoom: z })} options={[{ value: 'weeks', label: 'Weeks' }, { value: 'months', label: 'Months' }, { value: 'quarters', label: mobile ? 'Qtrs' : 'Quarters' }]} />
        <span className="muted small">Group</span>
        <Select size="sm" className="inline" label="Group by" value={prefs.group} onChange={g => setPrefs({ group: g })}
          options={[{ value: 'project', label: 'Project' }, { value: 'team', label: 'Team' }, { value: 'lead', label: 'Lead' }, { value: 'phase', label: 'Phase' }, { value: 'none', label: 'No grouping' }]} />
        <span className="spacer" />
        {!mobile && <span className="rm-legend">
          <span><i className="sw build" />Build &amp; AI testing</span>
          <span><i className="sw test" />User testing</span>
          <span><i className="rm-diamond" />Handover</span>
          <span><Icon name="flag" size={12} className="rm-flag" />Target launch</span>
          <span><i className="sw risk" />At risk</span>
        </span>}
      </div>
      <div className="rm-scroll" ref={scroller} style={{ ['--namew' as string]: NAMEW + 'px', ['--rowh' as string]: ROWH + 'px' }}>
        <div className="rm-canvas" style={{ width: NAMEW + W }}>
          <div className="rm-header">
            <div className="rm-corner">{dated.length} epic{dated.length === 1 ? '' : 's'}{prefs.group === 'project' ? ` · ${groups.length} project${groups.length === 1 ? '' : 's'}` : ''}</div>
            <div className="rm-scale" style={{ width: W }}>
              <div className="rm-upper">{ticks.upper.map(t => <span key={t.x + t.label} style={{ left: t.x }}>{t.label}</span>)}</div>
              <div className="rm-lower">{ticks.lower.map(t => <span key={t.x} className={t.strong ? 'strong' : ''} style={{ left: t.x }}>{t.label}</span>)}</div>
              <span className="rm-today-pill" style={{ left: X(today) }}>{shortDate(today)}</span>
            </div>
          </div>
          <div className="rm-rows">
            <div className="rm-grid" style={{ left: NAMEW, width: W }} aria-hidden>
              {prefs.zoom === 'weeks' && Array.from({ length: Math.ceil(range.days / 7) }, (_, i) => <span key={'we' + i} className="rm-weekend" style={{ left: (i * 7 + 5) * px, width: 2 * px }} />)}
              {ticks.lower.map(t => <span key={t.x} className={`rm-vline ${t.strong ? 'strong' : ''}`} style={{ left: t.x }} />)}
              <span className="rm-today" style={{ left: X(today) + (prefs.zoom === 'weeks' ? px / 2 : 0) }} />
            </div>
            {!dated.length && <div className="rm-row empty"><div className="rm-name muted small">No epic has a target launch date yet. Set one below, or on an epic's page.</div></div>}
            {groups.map(g => {
              const isClosed = closed.has(g.key)
              return (
                <React.Fragment key={g.key}>
                  {prefs.group !== 'none' && <div className="rm-group"><button type="button" className="rm-name rm-group-btn" aria-expanded={!isClosed} onClick={() => toggle(g.key)}>
                    <Icon name="chevron-right" size={13} className={`rm-caret ${isClosed ? '' : 'open'}`} />{g.icon}<span className="ellipsis">{g.label}</span><span className="group-count">{g.items.length}</span>
                  </button></div>}
                  {!isClosed && g.items.map(e => {
                    const s = span(e)
                    const left = X(s.start), width = Math.max(px, (diffDays(s.end, s.start) + 1) * px)
                    const h = handoverOf(s.end, e.test_days)
                    const testW = e.user_testing === false ? 0 : Math.min(width, Math.max(0, (diffDays(s.end, h) + 1) * px))
                    const buildW = width - testW
                    const dragging = drag?.id === e.id
                    const t = total(e)
                    const inside = buildW > e.title.length * 7 + (t ? 64 : 30)
                    rowIndex++
                    return (
                      <div key={g.key + e.id} className={`rm-row ${rowIndex % 2 ? '' : 'alt'} ${selected === e.id ? 'sel' : ''}`} data-pocket-ask={`issue:${e.id}`}>
                        <button type="button" className="rm-name rm-name-btn" onClick={() => onSelect(e.id)} title={`${e.identifier} ${e.title}`}>
                          <span className="rm-dot" style={{ background: STAGE_COLOR[e.stage] }} title={STAGE_LABEL[e.stage]} />
                          <span className="ellipsis grow">{e.title}</span>
                          {!mobile && <PersonAvatar person={app.person(e.assignee_id)} size={18} />}
                        </button>
                        <div className="rm-track" style={{ width: W }}>
                          <div className={`rm-bar rm-ebar ${!e.start_date ? 'partial' : ''} ${dragging ? 'dragging' : ''} ${e.can_edit ? 'editable' : ''} ${e.risk ? 'late' : ''} ${selected === e.id ? 'sel' : ''}`}
                            style={{ left, width }} role="button" tabIndex={0} aria-label={`${e.title}: ${shortDate(s.start)} to ${shortDate(s.end)}`}
                            title={`${e.identifier} ${e.title}\nBuild & AI testing: ${shortDate(s.start)} → ${shortDate(h)}\n${e.user_testing === false ? `No user testing · target launch ${shortDate(s.end)}` : `User testing: ${shortDate(h)} → ${shortDate(s.end)} (target launch)`}\n${e.done}/${t} tickets done · ${STAGE_LABEL[e.stage]}`}
                            onPointerDown={down(e, 'move')} onClick={() => { if (!e.can_edit) onSelect(e.id) }} onKeyDown={ev => { if (ev.key === 'Enter') onSelect(e.id) }}>
                            <span className="rm-seg build" style={{ width: buildW }}><span className="rm-fill" style={{ width: `${pct(e.done, t)}%` }} /></span>
                            <span className={`rm-seg test ${buildW > 0 ? 'cut' : ''}`} style={{ width: testW }}>{testW >= 40 && <span className="rm-seg-tag">Test</span>}</span>
                            {inside && <span className="rm-label ellipsis" style={{ maxWidth: buildW }}>{e.title}{t > 0 && <span className="rm-count">{e.done}/{t}</span>}</span>}
                            {e.can_edit && <>
                              <span className="rm-handle l" onPointerDown={down(e, 'start')} onClick={ev => ev.stopPropagation()} aria-hidden />
                              <span className="rm-handle r" onPointerDown={down(e, 'end')} onClick={ev => ev.stopPropagation()} aria-hidden />
                            </>}
                          </div>
                          {buildW > 0 && testW > 0 && <span className="rm-diamond on-bar" style={{ left: left + buildW }} title={`Target handover · ${shortDate(h)}`} />}
                          <span className="rm-end" style={{ left: left + width + 8 }} title={`Target launch · ${shortDate(s.end)}`}>
                            <Icon name="flag" size={12} className="rm-flag" /><b>{shortDate(s.end)}</b>
                            {!inside && <span className="rm-end-title ellipsis">{e.title}</span>}
                          </span>
                          {dragging && <span className="rm-drag-tip" style={{ left: left + width / 2 }}>{shortDate(s.start)} → launch {shortDate(s.end)}{testW > 0 && ` · handover ${shortDate(h)}`}</span>}
                        </div>
                      </div>
                    )
                  })}
                </React.Fragment>
              )
            })}
          </div>
        </div>
        <Undated epics={epics.filter(e => !spanOf(e))} onSelect={onSelect} onSetDates={onSetDates} />
      </div>
    </>
  )
}

function Undated({ epics, onSelect, onSetDates }: { epics: EpicPlan[]; onSelect: (id: number) => void; onSetDates: (e: EpicPlan) => void }) {
  const app = useApp()
  if (!epics.length) return null
  return (
    <section className="rm-undated">
      <div className="rm-undated-head">
        <h3 className="section-title">Not on the timeline yet <span className="group-count">{epics.length}</span></h3>
        <span className="muted small">Give an epic a target launch date to put it on the timeline.</span>
      </div>
      <div className="rm-undated-list">
        {epics.map(e => {
          const p = app.project(e.project_id)
          return (
            <div key={e.id} className="rm-undated-row">
              <button type="button" className="rm-name-btn rm-undated-name" onClick={() => onSelect(e.id)}>
                <Icon name="epic" size={14} className="epic-mark" />
                <span className="ellipsis rm-undated-title">{e.title}</span>
              </button>
              <span className="rm-undated-meta faint small ellipsis">{p ? p.name : 'No project'} · {e.identifier}</span>
              <span className="rm-undated-lead"><PersonAvatar person={app.person(e.assignee_id)} size={18} /></span>
              <span className="rm-undated-phase"><PhaseChip e={e} /></span>
              <span className="rm-undated-act">{e.can_edit && <button type="button" className="btn sm" onClick={() => onSetDates(e)}><Icon name="calendar" size={14} />Set dates</button>}</span>
            </div>
          )
        })}
      </div>
    </section>
  )
}
