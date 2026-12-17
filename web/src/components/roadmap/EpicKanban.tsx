// The Roadmap as a Kanban: one column per phase of the testing flow (or per
// project). Epics move on by sign-offs, not by dragging.
import React from 'react'
import { useApp } from '../../lib/app-context'
import { shortDate } from '../../lib/dates'
import { PersonAvatar } from '../issue-bits'
import { Segmented } from '../ui'
import { EpicPlan, RISK_LABEL, STAGES, STAGE_COLOR, STAGE_LABEL, total } from '../../lib/roadmap'
import { TicketBar } from './EpicPlanBox'

export type KanbanBy = 'phase' | 'project'

export function EpicKanban({ epics, by, onBy, selected, onSelect, head }: { epics: EpicPlan[]; by: KanbanBy; onBy: (b: KanbanBy) => void; selected: number; onSelect: (id: number) => void; head?: React.ReactNode }) {
  const app = useApp()
  const sorted = [...epics].sort((a, b) => (a.launch_date || '9999').localeCompare(b.launch_date || '9999'))
  const cols = by === 'project'
    ? [...new Set(sorted.map(e => e.project_id || 0))].map(id => { const p = app.project(id); return { key: 'p' + id, label: p?.name || 'No project', color: p?.color || '#9aa0ad', cards: sorted.filter(e => (e.project_id || 0) === id) } })
    : STAGES.filter(s => (s !== 'no_dates' && s !== 'not_started') || sorted.some(e => e.stage === s)).map(s => ({ key: s, label: STAGE_LABEL[s], color: STAGE_COLOR[s], cards: sorted.filter(e => e.stage === s) }))
  return (
    <>
      <div className="view-bar">
        {head}
        <span className="muted small">Columns</span>
        <Segmented size="sm" label="Columns" value={by} onChange={onBy} options={[{ value: 'phase', label: 'Phase' }, { value: 'project', label: 'Project' }]} />
        <span className="spacer" />
        <span className="muted small">{epics.length} epic{epics.length === 1 ? '' : 's'} · click one for the deep dive</span>
      </div>
      <div className="rm-kanban">
        {cols.map(c => (
          <section key={c.key} className="rm-kcol" aria-label={c.label}>
            <div className="rm-kcol-head"><span className="rm-dot" style={{ background: c.color }} />{c.label}<span className="group-count">{c.cards.length}</span></div>
            {c.cards.map(e => {
              const p = app.project(e.project_id), t = total(e)
              const top = by === 'project' ? { label: e.ready ? 'Ready to launch' : STAGE_LABEL[e.stage], color: STAGE_COLOR[e.stage] } : { label: p?.name || 'No project', color: p?.color || '#9aa0ad' }
              return (
                <button key={e.id} type="button" className={`rm-kcard ${e.risk ? 'risk' : ''} ${selected === e.id ? 'sel' : ''}`} onClick={() => onSelect(e.id)}>
                  <span className="rm-wproj"><span className="rm-sq" style={{ background: top.color }} /><span className="ellipsis">{top.label}</span></span>
                  <span className="rm-wname">{e.title}</span>
                  <TicketBar e={e} />
                  <span className={`rm-ksub ${e.risk ? 'risk' : ''}`}>
                    <span>{e.risk ? RISK_LABEL[e.risk] + ' · ' : ''}{e.ready && by === 'phase' ? 'Ready to launch · ' : ''}{e.launch_date ? `Target launch ${shortDate(e.launch_date)}` : 'No target launch date'} · {e.done}/{t}</span>
                    <PersonAvatar person={app.person(e.assignee_id)} size={22} />
                  </span>
                </button>
              )
            })}
          </section>
        ))}
      </div>
    </>
  )
}
