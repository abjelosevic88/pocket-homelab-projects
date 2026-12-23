// "Make it an epic" on an issue: an epic has a project, a lead, Done when
// and both dates (ATH-976), so they're asked for here, filled from the issue.
import React, { useState } from 'react'
import { useApp } from '../../lib/app-context'
import type { IssueDetail } from '../../lib/types'
import { Modal } from '../ui'
import { EpicFields, type EpicDraft, epicMissing, joinAnd, openProjects } from './EpicFields'
import '../../styles/roadmap.css'

export function MakeEpicDialog({ issue: d, onClose, onMake }: { issue: IssueDetail; onClose: () => void; onMake: (f: EpicDraft) => Promise<void> }) {
  const app = useApp()
  const today = app.boot?.today || ''
  const p = d.epic_plan
  const [f, setF] = useState<EpicDraft>({ project_id: d.project_id || 0, assignee_id: d.assignee_id || 0, done_when: p?.done_when || '', start_date: p?.start_date || today, launch_date: p?.launch_date || '', user_testing: p?.user_testing })
  const [busy, setBusy] = useState(false)
  const missing = epicMissing(f, openProjects(app.projects, d.team_id).length > 0)
  const bad = !!f.start_date && !!f.launch_date && f.launch_date < f.start_date
  const make = async () => {
    if (missing.length || bad || busy) return
    setBusy(true)
    try { await onMake(f) } finally { setBusy(false) }
  }
  return (
    <Modal title={`Make ${d.identifier} an epic`} onClose={onClose} footer={<>
      {missing.length > 0 && <span className="epic-need grow">Still needed: {joinAnd(missing)}</span>}
      <button type="button" className="btn" onClick={onClose}>Cancel</button>
      <button type="button" className="btn primary" disabled={busy || bad || missing.length > 0} onClick={make}>Make it an epic</button>
    </>}>
      <p className="muted small" style={{ marginTop: 0 }}>An epic holds the issues of one bigger piece of work, and every epic has a project, a lead, Done when and two dates.
        {d.sub_issues.length > 0 && <> Its {d.sub_issues.length} sub-issue{d.sub_issues.length === 1 ? '' : 's'} become the epic’s issues.</>}
        {(d.parent || d.epic) && <> It stops being {d.parent ? `a sub-issue of ${d.parent.identifier}` : `part of ${d.epic!.identifier}`}: epics stand on their own.</>}</p>
      <EpicFields teamId={d.team_id} today={today} title={d.title} value={f} onChange={x => setF(c => ({ ...c, ...x }))} />
    </Modal>
  )
}
