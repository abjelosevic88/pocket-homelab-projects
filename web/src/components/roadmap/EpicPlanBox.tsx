// An epic's plan: Done when, ticket progress, start and target launch (the
// handover worked back from the launch) and the testing flow's sign-offs.
// Shown on the epic's page and in the Roadmap's side panel.
import React, { useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { useApp, emitChange } from '../../lib/app-context'
import { ago } from '../../lib/format'
import { shortDate } from '../../lib/dates'
import { Icon } from '../icons'
import { PersonAvatar, ProjectMark, personName } from '../issue-bits'
import { Switch, useToast } from '../ui'
import { EpicPlan, RISK_LABEL, STAGE_COLOR, STAGE_LABEL, STEP_DO, STEP_LABEL, STEP_WHO, Step, handoverOf, lastSigned, pct, planLines, savePlan, stepsOf, testsWithUsers, total } from '../../lib/roadmap'

export function PhaseChip({ e }: { e: Pick<EpicPlan, 'stage' | 'ready'> }) {
  const c = STAGE_COLOR[e.stage]
  return <span className="rm-phase" style={{ ['--ph' as string]: c }}>{e.ready ? 'Ready to launch' : STAGE_LABEL[e.stage]}</span>
}

export function RiskChip({ e }: { e: Pick<EpicPlan, 'risk'> }) {
  if (!e.risk) return null
  return <span className="rm-risk-chip" title={e.risk === 'behind' ? 'Fewer tickets done than the days gone by would need' : undefined}>{RISK_LABEL[e.risk]}</span>
}

/** Done / in progress bar of an epic's tickets. */
export function TicketBar({ e, height = 5 }: { e: EpicPlan; height?: number }) {
  const t = total(e)
  return <span className="rm-tbar" style={{ height }} role="img" aria-label={`${e.done} of ${t} tickets done, ${e.in_progress} in progress`}>
    <span className="d" style={{ width: `${pct(e.done, t)}%` }} /><span className="ip" style={{ width: `${pct(e.in_progress, t)}%` }} />
  </span>
}

export function EpicPlanBox({ plan, today, onChanged, header, openLink }: { plan: EpicPlan; today: string; onChanged: (p: EpicPlan | null) => void; header?: boolean; openLink?: boolean }) {
  const app = useApp()
  const { toast } = useToast()
  const [busy, setBusy] = useState(false)
  const [doneWhen, setDoneWhen] = useState(plan.done_when)
  const [editDW, setEditDW] = useState(false)
  useEffect(() => { setDoneWhen(plan.done_when); setEditDW(false) }, [plan.id, plan.done_when])
  const e = plan
  const can = e.can_edit
  const project = e.project_id ? app.projects.find(p => p.id === e.project_id) : undefined
  const lead = app.person(e.assignee_id)
  const t = total(e)

  const save = async (body: Parameters<typeof savePlan>[1], undo?: Parameters<typeof savePlan>[1], msg?: string) => {
    setBusy(true)
    try {
      const r = await savePlan(e.id, body)
      onChanged(r.plan)
      emitChange({ kind: 'epic', team_ids: [e.team_id], ids: [e.id] })
      if (msg) toast(msg, 'ok', undo ? { label: 'Undo', run: async () => { const u = await savePlan(e.id, undo); onChanged(u.plan); emitChange({ kind: 'epic', team_ids: [e.team_id], ids: [e.id] }) } } : undefined)
    } catch (err) { toast((err as Error).message, 'err') } finally { setBusy(false) }
  }
  const setDate = (k: 'start_date' | 'launch_date', v: string) => {
    if (v === e[k]) return
    if (!v && e[k]) { toast(k === 'start_date' ? 'An epic always has a start date' : 'An epic always has a target launch date', 'err'); return }
    const other = k === 'start_date' ? e.launch_date : e.start_date
    if (v && other && (k === 'start_date' ? v > other : v < other)) { toast('The target launch date is before the start date', 'err'); return }
    save({ [k]: v }, { [k]: e[k] }, k === 'launch_date' && v ? `Target launch ${shortDate(v)}${testsWithUsers(e) ? ` · handover ${shortDate(handoverOf(v, e.test_days))}` : ''}` : undefined)
  }
  const sign = (s: Step) => save({ sign_off: s }, { undo_sign_off: s }, s === 'launch' ? `${e.identifier} is launched` : `${STEP_LABEL[s]} signed off`)
  const last = lastSigned(e)
  const withUsers = testsWithUsers(e)
  const handedOver = !!e.sign_offs.handover || !!e.sign_offs.user_testing
  // ATH-975: an epic like "Clean up CI pipeline" needs no user testing
  const setUserTesting = (on: boolean) => save({ user_testing: on }, { user_testing: !on }, on ? `${e.identifier} goes through user testing again` : `${e.identifier} goes without user testing: Launch follows AI testing`)
  const lines = planLines(e, today, d => shortDate(d))

  return (
    <div className="epic-plan">
      {header && <div className="ep-head">
        <div className="ep-proj">{project ? <><ProjectMark icon={project.icon} color={project.color} size={13} />{project.name}</> : <span className="faint">No project</span>}</div>
        <h3>{e.title}</h3>
        <div className="ep-meta"><PersonAvatar person={lead} size={20} /><span>{lead ? personName(lead) : 'No lead'}</span><PhaseChip e={e} /><RiskChip e={e} /></div>
      </div>}
      {!header && (e.risk || e.ready) && <div className="ep-meta"><PhaseChip e={e} /><RiskChip e={e} /></div>}

      {!!e.missing?.length && <div className="ep-warn"><Icon name="alert" size={14} /><span>Every epic has a project, a lead, Done when and two dates. {e.identifier} still needs {e.missing.join(', ').replace(/, ([^,]*)$/, ' and $1')}.</span></div>}
      {e.risk === 'handover_late' && <div className="ep-warn"><Icon name="alert" size={14} />The target handover ({shortDate(e.handover_date)}) has passed and {e.identifier} isn't handed over yet. Move the launch date or hold the handover call.</div>}
      {e.risk === 'late' && <div className="ep-warn"><Icon name="alert" size={14} />The target launch ({shortDate(e.launch_date)}) has passed and {e.identifier} isn't launched.</div>}

      <div className="ep-done-when">
        <div className="ep-cap">DONE WHEN</div>
        {editDW ? <>
          <textarea className="ep-dw-input" autoFocus rows={3} value={doneWhen} maxLength={2000} placeholder="The outcome that tells everyone this is done, e.g. Meetings are on for every workspace."
            onChange={ev => setDoneWhen(ev.target.value)} onKeyDown={ev => { if (ev.key === 'Escape') { setDoneWhen(e.done_when); setEditDW(false) } if (ev.key === 'Enter' && (ev.metaKey || ev.ctrlKey)) { setEditDW(false); save({ done_when: doneWhen }) } }} />
          <div className="row gap-s mt-s"><button type="button" className="btn sm primary" disabled={busy || (!doneWhen.trim() && !!e.done_when)} title={!doneWhen.trim() && e.done_when ? 'An epic always says when it is done' : undefined} onClick={() => { setEditDW(false); save({ done_when: doneWhen }) }}>Save</button><button type="button" className="btn sm" onClick={() => { setDoneWhen(e.done_when); setEditDW(false) }}>Cancel</button></div>
        </> : <button type="button" className="ep-dw" disabled={!can} onClick={() => setEditDW(true)}>{e.done_when || <span className="faint">{can ? 'Add what "done" means for this epic…' : 'Not written yet.'}</span>}</button>}
      </div>

      <div className="ep-sec">
        <div className="ep-title">Progress (tickets) · {e.done}/{t} done</div>
        <TicketBar e={e} height={8} />
        <div className="ep-tiles">
          <div><b>{e.open}</b><span>Open</span></div>
          <div><b className="ip">{e.in_progress}</b><span>In progress</span></div>
          <div><b className="d">{e.done}</b><span>Done</span></div>
        </div>
      </div>

      <div className="ep-sec">
        <div className="ep-title">Dates</div>
        <div className="ep-hint">{withUsers
          ? <>You set two dates. Target handover is {e.test_days} days before the target launch date; everything before it is build &amp; AI testing rounds.</>
          : <>You set two dates. No user testing for this epic: build &amp; AI testing rounds run up to the target launch date.</>}</div>
        <div className="ep-dates">
          <label>1 · Start date<input type="date" value={e.start_date} disabled={!can || busy} max={e.launch_date || undefined} onChange={ev => setDate('start_date', ev.target.value)} /></label>
          <label>2 · Target launch date<input type="date" value={e.launch_date} disabled={!can || busy} min={e.start_date || undefined} onChange={ev => setDate('launch_date', ev.target.value)} /></label>
        </div>
        {e.days_left !== null && e.phase !== 'launched' && <div className={`ep-left ${e.days_left < 0 ? 'late' : ''}`}>
          {e.days_left >= 0 ? <><b>{e.days_left}</b> day{e.days_left === 1 ? '' : 's'} of build &amp; AI testing left until the {withUsers ? 'handover' : 'launch'}</> : <>{withUsers ? 'Handover' : 'Launch'} overdue by <b>{-e.days_left}</b> day{e.days_left === -1 ? '' : 's'}</>}
        </div>}
        {lines.length > 0 && <>
          <div className="ep-cap mt-m">PLAN, WORKED BACK FROM THE TARGET LAUNCH DATE</div>
          <div className="ep-plan">
            {lines.map(l => <div key={l.label} className={`ep-line ${l.kind}`}>
              <span className="ep-mark">{l.kind === 'milestone' ? <svg width="13" height="13" viewBox="0 0 12 12" aria-hidden><path d="M6 1L11 11H1Z" fill={l.color} /></svg> : <span className="ep-bar" style={{ background: l.color }} />}</span>
              <span className="grow"><span className="ep-l">{l.label}{l.input && <span className="ep-input">INPUT</span>}</span><span className="ep-s">{l.sub}</span></span>
              <span className="ep-d">{l.date}{l.now && <span className="ep-now">Now</span>}</span>
            </div>)}
          </div>
        </>}
        {!e.launch_date && <p className="muted small">Set a start date and a target launch date to plan this epic.</p>}
      </div>

      <div className="ep-sec">
        <div className="ep-title row">Testing flow<span className="spacer" />
          {e.user_testing !== undefined && <label className="row small muted ep-ut" style={{ gap: 8, fontWeight: 500 }}
            title={handedOver && withUsers ? 'Handed over to the user testers already: take the handover back first' : 'Some epics need no user testing, e.g. Clean up CI pipeline'}>
            <Switch size="sm" checked={withUsers} disabled={!can || busy || (withUsers && handedOver)} onChange={setUserTesting} />User testing</label>}
        </div>
        {!withUsers ? <div className="ep-hint">Each step is signed off in order. No user testing for this epic: no handover call, and Launch follows the AI testing sign-off. Its issues don't wait for the user testers on Releases.</div>
        : <div className="ep-hint">Each step is signed off in order. {e.testers.length ? <>User testing is signed off by {e.testers.map(id => personName(app.person(id))).join(' or ')}.</> : <>Any member signs user testing off (set user testers in Team settings → Releases).</>} No launch without the user testing sign-off.</div>}
        <ol className="ep-steps">
          {stepsOf(e).map(s => {
            const so = e.sign_offs[s]
            const isNext = e.next === s
            return <li key={s} className={so ? 'done' : isNext ? 'next' : ''}>
              <span className="ep-dot">{so ? <Icon name="check" size={12} /> : null}</span>
              <span className="grow">
                <span className="ep-l">{STEP_LABEL[s]}</span>
                <span className="ep-s">{so ? <>{so.by ? personName(app.person(so.by)) : 'Pocket Projects'} · {ago(so.at)}</> : s === 'user_testing' && e.testing_day > 0 ? <>Day {e.testing_day} of {e.test_days} · until {shortDate(e.testing_until)}</> : STEP_WHO[s]}</span>
                {s === 'ai_testing' && e.ui_tests && <span className="ep-s" title="The newest UI test of each done issue of this epic. For information: it signs nothing off.">
                  UI tests: {e.ui_tests.passed} passed · {e.ui_tests.look} need a look · {e.ui_tests.failed} failed · {e.ui_tests.not_run} not run</span>}
              </span>
              {isNext && e.can_sign && <button type="button" className={`btn sm ${s === 'launch' ? 'primary' : ''}`} disabled={busy} onClick={() => sign(s)}>{STEP_DO[s]}</button>}
              {isNext && !e.can_sign && can && s === 'user_testing' && <span className="faint small">Testers sign this off</span>}
              {so && last === s && can && <button type="button" className="btn ghost sm" disabled={busy} title="Take this sign-off back" onClick={() => save({ undo_sign_off: s }, undefined, `${STEP_LABEL[s]} sign-off taken back`)}>Undo</button>}
            </li>
          })}
        </ol>
      </div>
      {openLink && <Link className="ep-open" to={`/issue/${e.identifier}`}>Open epic {e.identifier} →</Link>}
    </div>
  )
}
