// The Roadmap's "This week" (Milestones): target launches, target handovers
// and start dates in a week or a month, and what is in build & AI testing
// then. In the current period, launches and handovers that were missed stay
// at the top (Overdue) until the epic moves on or its dates move.
import React from 'react'
import { useApp } from '../../lib/app-context'
import { addDays, addMonths, isoDay, parse, shortDate } from '../../lib/dates'
import { Icon } from '../icons'
import { PersonAvatar, personName } from '../issue-bits'
import { Segmented } from '../ui'
import { EpicPlan, STAGE_COLOR, total } from '../../lib/roadmap'
import { PhaseChip, RiskChip, TicketBar } from './EpicPlanBox'

const WD = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat']
const MON = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec']
const MON_LONG = ['January', 'February', 'March', 'April', 'May', 'June', 'July', 'August', 'September', 'October', 'November', 'December']

export type Period = 'week' | 'month'
const monday = (d: string) => addDays(d, -((parse(d).getDay() + 6) % 7))
const monthStart = (d: string) => isoDay(new Date(parse(d).getFullYear(), parse(d).getMonth(), 1))
/** The first day of the period that holds day. */
export const periodStart = (day: string, p: Period) => (p === 'month' ? monthStart(day) : monday(day))
export const periodEnd = (start: string, p: Period) => (p === 'month' ? addMonths(start, 1) : addDays(start, 7))

interface Item { e: EpicPlan; date: string; overdue?: boolean }

export function ThisWeek({ epics, today, period, start, onPeriod, onStart, onSelect, head }: {
  epics: EpicPlan[]; today: string; period: Period; start: string; onPeriod: (p: Period) => void; onStart: (d: string) => void; onSelect: (id: number) => void; head?: React.ReactNode
}) {
  const from = start, to = periodEnd(start, period)
  const isCur = from === periodStart(today, period)
  const inP = (d: string) => !!d && d >= from && d < to
  const unit = period === 'month' ? 'month' : 'week'
  const inThis = (isCur ? 'this ' : 'in this ') + unit
  const dated = epics.filter(e => e.launch_date)
  const live = (e: EpicPlan) => e.phase !== 'launched'
  const byDate = (a: Item, b: Item) => (a.overdue === b.overdue ? a.date.localeCompare(b.date) : a.overdue ? -1 : 1)

  const launches: Item[] = [
    ...(isCur ? dated.filter(e => live(e) && e.launch_date < from).map(e => ({ e, date: e.launch_date, overdue: true })) : []),
    ...dated.filter(e => inP(e.launch_date)).map(e => ({ e, date: e.launch_date })),
  ].sort(byDate)
  const handovers: Item[] = [
    ...(isCur ? dated.filter(e => live(e) && !!e.handover_date && !e.sign_offs.handover && e.handover_date < from && e.launch_date >= from).map(e => ({ e, date: e.handover_date, overdue: true })) : []),
    ...dated.filter(e => inP(e.handover_date)).map(e => ({ e, date: e.handover_date })),
  ].sort(byDate)
  const starts: Item[] = epics.filter(e => inP(e.start_date)).map(e => ({ e, date: e.start_date })).sort(byDate)
  const running: Item[] = dated.filter(e => live(e) && e.start_date && e.start_date < to && (e.handover_date || e.launch_date) > from).map(e => ({ e, date: e.handover_date || e.launch_date })).sort(byDate)

  const label = period === 'month'
    ? `${isCur ? 'This month · ' : ''}${MON_LONG[parse(from).getMonth()]} ${parse(from).getFullYear()}`
    : `${isCur ? 'This week · ' : 'Week of '}${shortDate(from)} – ${shortDate(addDays(to, -1))}`

  const cols: { key: string; title: string; hint: string; tri?: string; bar?: string; items: Item[]; empty: string; monthTile?: boolean }[] = [
    { key: 'launch', title: 'Target launches', hint: 'Outcome goes live', tri: 'var(--rm-launch)', items: launches, empty: `No target launches ${inThis}` },
    { key: 'handover', title: 'Target handovers', hint: 'Into user testing: who tests what', tri: STAGE_COLOR.handover, items: handovers, empty: `No target handovers ${inThis}` },
    { key: 'start', title: 'Start dates', hint: 'Build & AI testing kicks off', tri: '#9aa0ad', items: starts, empty: `Nothing starts ${inThis}` },
    { key: 'running', title: 'Build & AI testing rounds', hint: `Running ${inThis} · date = handover`, bar: STAGE_COLOR.build, items: running, empty: `Nothing in build & AI testing ${inThis}`, monthTile: true },
  ]

  return (
    <div className="rm-week-wrap">
      <div className="view-bar">
        {head}
        <Segmented size="sm" label="Period" value={period} onChange={onPeriod} options={[{ value: 'week', label: 'Week' }, { value: 'month', label: 'Month' }]} />
        <button type="button" className="btn sm icon-only" aria-label={`Previous ${unit}`} onClick={() => onStart(period === 'month' ? addMonths(from, -1) : addDays(from, -7))}><Icon name="chevron-left" size={14} /></button>
        <button type="button" className="btn sm" onClick={() => onStart(periodStart(today, period))}>{period === 'month' ? 'This month' : 'This week'}</button>
        <button type="button" className="btn sm icon-only" aria-label={`Next ${unit}`} onClick={() => onStart(to)}><Icon name="chevron-right" size={14} /></button>
        <h2 className="rm-week-title">{label}</h2>
        <span className="muted small">{epics.length} epic{epics.length === 1 ? '' : 's'}</span>
      </div>
      <div className="rm-week">
        {cols.map(c => (
          <section key={c.key} className="rm-wcol" aria-label={c.title}>
            <div className="rm-wcol-head">
              {c.tri ? <svg width="15" height="15" viewBox="0 0 12 12" aria-hidden><path d="M6 1L11 11H1Z" fill={c.tri} /></svg> : <span className="rm-wbar" style={{ background: c.bar }} />}
              <h3>{c.title}</h3><span className="rm-wcount">{c.items.length}</span>
            </div>
            <div className="rm-whint">{c.hint}</div>
            {!c.items.length && <div className="rm-wempty">{c.empty}</div>}
            {c.items.map(it => <WeekCard key={c.key + it.e.id} it={it} kind={c.key} monthTile={!!c.monthTile} onSelect={onSelect} />)}
          </section>
        ))}
      </div>
    </div>
  )
}

function WeekCard({ it, kind, monthTile, onSelect }: { it: Item; kind: string; monthTile: boolean; onSelect: (id: number) => void }) {
  const app = useApp()
  const { e } = it
  const d = parse(it.date)
  const p = app.project(e.project_id)
  const t = total(e)
  return (
    <button type="button" className={`rm-wcard ${it.overdue ? 'overdue' : ''} ${e.risk ? 'risk' : ''}`} onClick={() => onSelect(e.id)}>
      <span className="rm-tile"><span>{monthTile || it.overdue ? MON[d.getMonth()] : WD[d.getDay()]}</span><b>{d.getDate()}</b></span>
      <span className="rm-wbody">
        <span className="rm-wproj"><span className="rm-sq" style={{ background: p?.color || 'var(--muted)' }} /><span className="ellipsis">{p?.name || 'No project'}</span></span>
        <span className="rm-wname">{e.title}</span>
        <span className="rm-wprog"><TicketBar e={e} /><span className="rm-ratio">{e.done}/{t}</span><PersonAvatar person={app.person(e.assignee_id)} size={22} /></span>
        <span className="rm-wtags">
          {it.overdue && <span className="rm-risk-chip">Overdue</span>}
          <PhaseChip e={e} />
          {!it.overdue && <RiskChip e={e} />}
          {kind === 'handover' && e.testers.length > 0 && <span className="faint small">Testers: {e.testers.map(id => personName(app.person(id))).join(', ')}</span>}
          {kind === 'running' && e.days_left !== null && <span className="faint small">{e.days_left >= 0 ? `${e.days_left} days left` : `${-e.days_left} days over`}</span>}
        </span>
      </span>
    </button>
  )
}
