// The Roadmap as a table of epics for the monthly planning: sort by any
// column (kept in the address), dates edited in place.
import React from 'react'
import { useApp } from '../../lib/app-context'
import { shortDate } from '../../lib/dates'
import { Icon } from '../icons'
import { PersonAvatar, personName } from '../issue-bits'
import { useToast } from '../ui'
import { EpicPlan, STAGES, savePlan, total } from '../../lib/roadmap'
import { PhaseChip, RiskChip, TicketBar } from './EpicPlanBox'

export type SortKey = 'epic' | 'project' | 'phase' | 'start' | 'handover' | 'launch' | 'progress' | 'lead'
const COLS: { key: SortKey | 'done_when'; label: string; w?: string }[] = [
  { key: 'epic', label: 'Epic', w: '24%' }, { key: 'project', label: 'Project', w: '12%' }, { key: 'phase', label: 'Phase', w: '10%' },
  { key: 'start', label: 'Start date' }, { key: 'handover', label: 'Handover' }, { key: 'launch', label: 'Target launch' },
  { key: 'progress', label: 'Progress (tickets)', w: '12%' }, { key: 'lead', label: 'Lead' }, { key: 'done_when', label: 'Done when', w: '18%' },
]

export function sortEpics(list: EpicPlan[], key: SortKey, desc: boolean, names: { project: (e: EpicPlan) => string; lead: (e: EpicPlan) => string }): EpicPlan[] {
  const val = (e: EpicPlan): string | number => {
    switch (key) {
      case 'epic': return e.title.toLowerCase()
      case 'project': return names.project(e).toLowerCase()
      case 'phase': return STAGES.indexOf(e.stage)
      case 'start': return e.start_date || '9999'
      case 'handover': return e.handover_date || '9999'
      case 'launch': return e.launch_date || '9999'
      case 'progress': return total(e) ? e.done / total(e) : -1
      case 'lead': return names.lead(e).toLowerCase()
    }
  }
  return [...list].sort((a, b) => { const x = val(a), y = val(b); const c = x < y ? -1 : x > y ? 1 : a.title.localeCompare(b.title); return desc ? -c : c })
}

export function EpicTable({ epics, sort, desc, onSort, selected, onSelect, onSaved, head }: {
  epics: EpicPlan[]; sort: SortKey; desc: boolean; onSort: (k: SortKey) => void; selected: number; onSelect: (id: number) => void; onSaved: () => void; head?: React.ReactNode
}) {
  const app = useApp()
  const { toast } = useToast()
  const setDate = async (e: EpicPlan, k: 'start_date' | 'launch_date', v: string) => {
    if (v === e[k]) return
    try {
      await savePlan(e.id, { [k]: v })
      onSaved()
      toast(`${e.identifier}: ${k === 'start_date' ? 'start' : 'target launch'} ${v ? shortDate(v) : 'cleared'}`, 'ok', { label: 'Undo', run: async () => { await savePlan(e.id, { [k]: e[k] }); onSaved() } })
    } catch (err) { toast((err as Error).message, 'err') }
  }
  return (
    <>
      {head && <div className="view-bar">{head}<span className="spacer" /><span className="muted small">{epics.length} epic{epics.length === 1 ? '' : 's'} · click one for the deep dive</span></div>}
      <div className="rm-table-wrap">
        <table className="rm-table">
          <thead><tr>{COLS.map(c => (
            <th key={c.key} scope="col" style={{ width: c.w }} aria-sort={sort === c.key ? (desc ? 'descending' : 'ascending') : undefined}>
              {c.key === 'done_when' ? c.label : <button type="button" className="rm-th" onClick={() => onSort(c.key as SortKey)}>{c.label}{sort === c.key && <Icon name={desc ? 'chevron-down' : 'chevron-up'} size={12} />}</button>}
            </th>))}</tr></thead>
          <tbody>
            {!epics.length && <tr><td colSpan={COLS.length} className="muted small rm-empty-cell">No epics match.</td></tr>}
            {epics.map(e => {
              const p = app.project(e.project_id), lead = app.person(e.assignee_id), t = total(e)
              return (
                <tr key={e.id} className={selected === e.id ? 'sel' : ''} onClick={ev => { if (!(ev.target as HTMLElement).closest('input, button')) onSelect(e.id) }}>
                  <th scope="row"><button type="button" className="rm-cell-name" onClick={() => onSelect(e.id)}><span className="ellipsis">{e.title}</span><span className="faint small">{e.identifier}</span></button><RiskChip e={e} /></th>
                  <td><span className="rm-wproj"><span className="rm-sq" style={{ background: p?.color || 'var(--muted)' }} /><span className="ellipsis">{p?.name || 'No project'}</span></span></td>
                  <td><PhaseChip e={e} /></td>
                  <td><DateCell value={e.start_date} max={e.launch_date} disabled={!e.can_edit} onChange={v => setDate(e, 'start_date', v)} label={`Start date of ${e.title}`} /></td>
                  <td className="rm-num">{e.handover_date ? shortDate(e.handover_date) : '—'}</td>
                  <td><DateCell value={e.launch_date} min={e.start_date} disabled={!e.can_edit} onChange={v => setDate(e, 'launch_date', v)} label={`Target launch date of ${e.title}`} /></td>
                  <td><span className="rm-wprog"><TicketBar e={e} height={6} /><span className="rm-ratio">{e.done}/{t}</span></span></td>
                  <td><span className="rm-lead" title={personName(lead)}><PersonAvatar person={lead} size={22} /></span></td>
                  <td className="rm-dw-cell" title={e.done_when}>{e.done_when || <span className="faint">—</span>}</td>
                </tr>
              )
            })}
          </tbody>
        </table>
      </div>
    </>
  )
}

function DateCell({ value, min, max, disabled, onChange, label }: { value: string; min?: string; max?: string; disabled: boolean; onChange: (v: string) => void; label: string }) {
  if (disabled) return <span className="rm-num">{value ? shortDate(value) : '—'}</span>
  return <input type="date" className="rm-date" aria-label={label} value={value} min={min || undefined} max={max || undefined} onChange={ev => onChange(ev.target.value)} />
}
