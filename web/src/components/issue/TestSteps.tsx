// "How to test" on an issue: the steps a user tester follows, in plain words.
// Pocket AI writes them from the issue and its pull requests (in the
// background, a few minutes); anyone who may edit the issue can correct them,
// write them by hand or ask for new ones with a note. Shown on the issue page
// and, folded into a row, on the testers' list on Releases.
import { useCallback, useEffect, useState } from 'react'
import { useApp, useLive } from '../../lib/app-context'
import { ago } from '../../lib/format'
import { Markdown } from '../../lib/markdown'
import { getTestSteps, putTestSteps, stopTestSteps, writeTestSteps, type TestSteps } from '../../lib/test-steps'
import { Icon } from '../icons'
import { personName } from '../issue-bits'
import { MarkdownEditor } from '../MarkdownEditor'
import { copyText, errMsg, Popover, rectOf, Spinner, useToast, type Anchor } from '../ui'
import '../../styles/test-steps.css'

const STARTER = `**What changed:** \n\n**Before you start**\n- \n\n**Steps**\n1. … → you should see …\n2. \n\n**Also check**\n- `

/** The steps of one issue, loaded here (a row on Releases). */
export function useTestSteps(issueId: number, teamId: number) {
  const [steps, setSteps] = useState<TestSteps | null | undefined>(undefined)
  const load = useCallback(() => { getTestSteps(issueId).then(setSteps).catch(() => setSteps(null)) }, [issueId])
  useEffect(() => { load() }, [load])
  useLive(load, ['issue'], [teamId])
  return [steps, setSteps] as const
}

/** steps: null = none yet. offer: show the empty state (offer to write them)
 *  rather than nothing. embedded: inside a Releases row, without the section's own title. */
export function TestStepsSection({ issue, steps, canEdit, offer, embedded, onChanged }: {
  issue: { id: number; identifier: string; team_id: number }; steps: TestSteps | null; canEdit: boolean; offer: boolean; embedded?: boolean
  onChanged: (s: TestSteps | null) => void
}) {
  const app = useApp()
  const { toast } = useToast()
  const [busy, setBusy] = useState(false)
  const [editing, setEditing] = useState(false)
  const [draft, setDraft] = useState('')
  const [ask, setAsk] = useState<Anchor | null>(null)
  const [note, setNote] = useState('')
  const body = steps?.body || ''
  const writing = steps?.state === 'writing'
  const failed = steps?.state === 'failed'
  useEffect(() => { setEditing(false); setAsk(null) }, [issue.id])
  if (!steps && !(offer && canEdit)) return null

  const run = async (what: () => Promise<TestSteps | null>, ok?: string) => {
    setBusy(true)
    try { onChanged(await what()); if (ok) toast(ok) } catch (e) { toast(errMsg(e), 'err') } finally { setBusy(false) }
  }
  const write = (n = '') => { setAsk(null); setNote(''); return run(() => writeTestSteps(issue.id, n), 'Pocket AI is writing the test steps. It takes a few minutes; you can leave this page.') }
  const save = async () => { await run(() => putTestSteps(issue.id, draft), draft.trim() ? 'Test steps saved' : 'Test steps removed'); setEditing(false) }
  const startEdit = () => { setDraft(body || STARTER); setEditing(true) }
  const author = app.person(steps?.written_by ?? null)
  const meta = body && steps?.written_at
    ? `${steps.source === 'ai' ? `Written by Pocket AI${author ? ` for ${personName(author)}` : ''}` : `Written by ${author ? personName(author) : 'someone'}`} · ${ago(steps.written_at)}`
    : ''

  const actions = canEdit && !editing && <span className="ts-actions">
    {body && <button type="button" className="btn ghost sm" onClick={() => copyText(`How to test ${issue.identifier}\n\n${body}`).then(() => toast('Copied the test steps'))} title="Copy the steps as text"><Icon name="copy" size={13} />Copy</button>}
    {body && <button type="button" className="btn ghost sm" disabled={busy} onClick={startEdit}><Icon name="edit" size={13} />Edit</button>}
    {body && !writing && <button type="button" className="btn ghost sm" disabled={busy} onClick={e => setAsk(rectOf(e.currentTarget))}
      title="Pocket AI reads the ticket and its pull requests again and writes new steps; these stay until the new ones are in"><Icon name="sparkles" size={13} />Write again…</button>}
  </span>
  const content = <>
    {writing && !steps?.waiting_since && <div className="ts-note ts-writing" role="status">
      <span className="ts-pulse" />
      <span className="grow">Pocket AI is writing {body ? 'new test steps' : 'the test steps'}{steps?.started_at ? ` · started ${ago(steps.started_at)}` : ''}.
        <span className="muted"> It reads the ticket, its pull requests and the screens they change. This takes 5 to 15 minutes; you can leave the page.</span></span>
      {canEdit && <button type="button" className="btn ghost sm" disabled={busy} onClick={() => run(() => stopTestSteps(issue.id))}>Stop</button>}
    </div>}
    {writing && !!steps?.waiting_since && <div className="ts-note ts-waiting" role="alert">
      <Icon name="alert" size={14} />
      <span className="grow"><b>Pocket AI stopped to ask for an OK</b> · {ago(steps.waiting_since)}.
        <span className="muted"> {steps.url ? 'It goes on when you answer in its conversation.'
          : 'It goes on when the person whose Pocket AI writes the steps answers in its conversation. Or stop it and write them again.'}</span></span>
      {steps.url && <a className="btn sm" href={steps.url} target="_blank" rel="noreferrer">Open the conversation</a>}
      {canEdit && <button type="button" className="btn ghost sm" disabled={busy} onClick={() => run(() => stopTestSteps(issue.id))}>Stop</button>}
    </div>}
    {failed && <div className="ts-note ts-failed" role="alert">
      <Icon name="alert" size={14} />
      <span className="grow">Pocket AI could not write {body ? 'new steps' : 'the steps'}{steps?.error && steps.error !== 'Stopped' ? `: ${steps.error}` : steps?.error === 'Stopped' ? ': it was stopped' : ''}</span>
      {canEdit && <button type="button" className="btn sm" disabled={busy} onClick={() => write(steps?.note || '')}><Icon name="refresh" size={13} />Try again</button>}
    </div>}
    {editing ? <div className="ts-edit">
      <MarkdownEditor value={draft} onChange={setDraft} autoFocus minRows={10} teamId={issue.team_id} issueRef={issue.id} issueIdent={issue.identifier}
        placeholder="1. Do this → you should see that." onSubmit={save} />
      <div className="row">
        <span className="muted xsmall">One thing to do per step, and what the tester should see. Save it empty to remove the steps.</span>
        <span className="spacer" style={{ flex: 1 }} />
        <button type="button" className="btn sm" onClick={() => setEditing(false)}>Cancel</button>
        <button type="button" className="btn primary sm" disabled={busy} onClick={save}>{busy ? <Spinner size={12} /> : null}Save</button>
      </div>
    </div>
      : body ? <div className="ts-body"><Markdown text={body} /></div>
      : !writing && canEdit ? <div className="ts-empty">
        <div className="muted">{failed ? 'You can also write them by hand.' : 'No test steps yet. Pocket AI can write them from the ticket and its pull requests: where to go, what to do and what you should see.'}</div>
        <div className="row">
          {!failed && <button type="button" className="btn primary sm" disabled={busy} onClick={() => write()}>{busy ? <Spinner size={12} /> : <Icon name="sparkles" size={13} />}Write test steps</button>}
          <button type="button" className="btn sm" disabled={busy} onClick={startEdit}><Icon name="edit" size={13} />Write them by hand</button>
        </div>
      </div> : !writing && !failed ? <div className="ts-empty muted">No test steps yet.</div> : null}
    {ask && <Popover anchor={ask} onClose={() => setAsk(null)} width={360} label="Write the test steps again" prefer="below">
      <form className="stack rel-pop" onSubmit={e => { e.preventDefault(); write(note.trim()) }}>
        <div className="rel-pop-title">Write the test steps again</div>
        <textarea value={note} onChange={e => setNote(e.target.value)} rows={3} maxLength={2000} autoFocus placeholder="Anything to mind? E.g. “step 3 doesn’t exist any more”, “shorter”, “cover the admin role too” (optional)" />
        <div className="muted xsmall">The steps there now stay until the new ones are in.</div>
        <div className="row"><span className="spacer" style={{ flex: 1 }} /><button type="button" className="btn sm" onClick={() => setAsk(null)}>Cancel</button><button type="submit" className="btn primary sm"><Icon name="sparkles" size={13} />Write</button></div>
      </form>
    </Popover>}
  </>
  if (embedded) return (
    <div className="ts-embedded">
      <div className="ts-head"><b>How to test</b>{meta && <span className="muted xsmall">{meta}</span>}<span className="spacer" style={{ flex: 1 }} />{actions}</div>
      {content}
    </div>
  )
  return (
    <section className="ip-sec ts-sec" id="how-to-test">
      <div className="ip-sec-head">
        <h3><Icon name="checklist" size={15} />How to test</h3>
        {meta && <span className="count">{meta}</span>}
        <span className="spacer" />
        {actions}
      </div>
      <div className="ip-box ts-box">{content}</div>
    </section>
  )
}

/** The steps of a Releases row, loaded when the row opens. */
export function RowTestSteps({ issue, canEdit }: { issue: { id: number; identifier: string; team_id: number }; canEdit: boolean }) {
  const [steps, setSteps] = useTestSteps(issue.id, issue.team_id)
  if (steps === undefined) return null
  return <TestStepsSection issue={issue} steps={steps} canEdit={canEdit} offer embedded onChanged={setSteps} />
}
