// Team release lists, announcement tracking and release history.
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { api, REMOTE, V1 } from '../lib/api'
import { useRemotes } from '../lib/remotes'
import { emitChange, useApp, useLive } from '../lib/app-context'
import type { Team } from '../lib/types'
import { flagFromWords, flagWord, ignoreReleasePR, linkReleasePR, putIssueRelease, relDateTime, relDay, requestedLabel, type RelPR, type ReleaseInfo, type ReleasesView, type ShipRow, type TestInfo } from '../lib/releases'
import { IssueSearchPicker } from '../components/issues/IssueSearch'
import { Icon } from '../components/icons'
import { PersonAvatar, personName } from '../components/issue-bits'
import { FlagPopover, RequestedPopover } from '../components/issue/ReleaseBox'
import { RowTestSteps } from '../components/issue/TestSteps'
import { Select, type Option } from '../components/Select'
import { Confirm, Empty, errMsg, Loading, MenuButton, Prompt, rectOf, Spinner, useToast, type Anchor } from '../components/ui'
import FlagsPanel, { compareFlags } from './ReleaseFlags'
import HandOverDialog from './HandOverDialog'
import PageChangesPanel, { PagesWaiting } from './PageChanges'
import '../styles/releases.css'

type When = 'all' | 'told' | '7' | '30'
type ListView = 'ready' | 'flag' | 'test' | 'next' | 'waiting' | 'told'
type Group = 'none' | 'project' | 'epic' | 'flag'
type Testing = 'all' | 'none' | 'team' | 'user'
type View = ListView | 'history' | 'flags'

/** "1 day late": how far past its last test day. */
const lateWords = (t: { day: number; days: number }) => { const n = t.day - t.days; return `${n} ${n === 1 ? 'day' : 'days'} late` }
const firstName = (p: Parameters<typeof personName>[0]) => personName(p).split(' ')[0]

// Deadlines are calendar dates. Keep the same date in every time zone.
const dueDate = (t: TestInfo) => relDay(`${t.due_by}T00:00:00`)

function TestDeadline({ test }: { test: TestInfo }) {
  if (test.not_started) return <span className="rel-deadline" title={`Handed over before the engineer test: the ${test.days} days start when an engineer marks it tested`}>
    <Icon name="clock" size={15} />Days start at engineer test</span>
  const late = test.day - test.days
  const label = test.late ? `${late} ${late === 1 ? 'day' : 'days'} overdue`
    : test.soon ? (test.day === test.days ? 'Due today' : 'Due tomorrow') : `Due ${dueDate(test)}`
  return <span className={`rel-deadline ${test.late ? 'late' : test.soon ? 'soon' : ''}`} title={`Due ${dueDate(test)}`}>
    <Icon name={test.late ? 'clock' : 'calendar'} size={15} />{label}
  </span>
}

function ReleaseNavigation({ options, current, onChange }: {
  options: Option<View>[]; current: View; onChange: (view: View) => void
}) {
  const [tip, setTip] = useState<View | null>(null)
  useEffect(() => {
    if (!tip) return
    const dismiss = (event: KeyboardEvent) => { if (event.key === 'Escape') setTip(null) }
    document.addEventListener('keydown', dismiss)
    return () => document.removeEventListener('keydown', dismiss)
  }, [tip])

  return <nav className="rel-nav" aria-label="Release views">
    {options.map(({ value, icon, label, hint, description }) => (
      <button key={value} type="button" aria-current={current === value ? 'page' : undefined}
        className={value === 'history' ? 'rel-nav-history' : undefined}
        aria-label={label} aria-describedby={`rel-tip-${value}`}
        onMouseEnter={() => setTip(value)} onMouseLeave={() => setTip(null)}
        onFocus={() => setTip(value)} onBlur={() => setTip(null)}
        onClick={() => { setTip(null); onChange(value) }}>
        {icon}
        <span className="rel-nav-tip" role="tooltip" id={`rel-tip-${value}`} hidden={tip !== value}>
          <span aria-hidden="true">{label}</span>
          {hint != null && <span className="rel-count">{hint}</span>}
          {description && <span className="rel-nav-note">{description}</span>}
        </span>
      </button>
    ))}
  </nav>
}

export default function TeamReleases({ team }: { team: Team }) {
  const app = useApp()
  const page = useRef<HTMLDivElement>(null)
  const { toast } = useToast()
  const [search, setSearch] = useSearchParams()
  const [v, setV] = useState<ReleasesView | null>(null)
  const [handOver, setHandOver] = useState(false)
  const pair = useRemotes().find(r => r.id === REMOTE)?.flag_comparisons?.[team.key]
  const flags = useMemo(() => v?.flags && compareFlags(v.flags, pair), [v?.flags, pair])
  const [err, setErr] = useState('')
  const [q, setQ] = useState('')
  const [client, setClient] = useState<number>(0)
  const [req, setReq] = useState<string>('all')
  const [owner, setOwner] = useState<number>(0)
  const [project, setProject] = useState<number>(0)
  const [epic, setEpic] = useState<number>(0)
  const [when, setWhen] = useState<When>('all')
  const [testing, setTesting] = useState<Testing>('all')
  const [group, setGroup] = useState<Group>(() => (localStorage.getItem('rel-group') as Group) || 'none')
  const [busy, setBusy] = useState(0)
  const [edit, setEdit] = useState<{ row: ShipRow; at: Anchor } | null>(null)
  const [flagEdit, setFlagEdit] = useState<{ row: ShipRow; at: Anchor } | null>(null)
  const [open, setOpen] = useState<number>(0)
  const [showUnlinked, setShowUnlinked] = useState(false)
  const [linkPR, setLinkPR] = useState<ShipRow | null>(null)
  const [filtersOpen, setFiltersOpen] = useState(false)
  const [details, setDetails] = useState(0)
  const [confirm, setConfirm] = useState<{ title: string; message: string; label: string; run: () => void } | null>(null)
  const asked = search.get('view')
  const setView = (x: View) => {
    setDetails(0)
    page.current?.scrollTo(0, 0)
    const n = new URLSearchParams(search)
    if (x === 'ready') n.delete('view')
    else n.set('view', x)
    setSearch(n, { replace: true })
  }
  const load = useCallback(() => {
    api.get<ReleasesView>(`${V1}/teams/${team.key}/releases`).then(r => { setV(r); setErr('') }).catch(e => setErr(errMsg(e)))
  }, [team.key])
  useEffect(() => { load() }, [load])
  useLive(load, ['issue', 'team'], [team.id])
  useEffect(() => { localStorage.setItem('rel-group', group) }, [group])

  const lastTold = useMemo(() => {
    let t = ''
    for (const x of v?.told || []) if (x.told_at && x.told_at > t) t = x.told_at
    return t
  }, [v])
  const match = useCallback((x: ShipRow) => {
    if (client && x.client_id !== client) return false
    if (req !== 'all' && x.requested !== (req === 'none' ? '' : req)) return false
    if (owner && x.assignee_id !== owner) return false
    if (project && (project === -1 ? x.project_id : x.project_id !== project)) return false
    if (epic && (epic === -1 ? x.epic_id : x.epic_id !== epic)) return false
    if (testing === 'none' && (x.tested_at || x.handed_over_at)) return false
    if (testing === 'team' && ((!x.tested_at && !x.handed_over_at) || x.user_tested_at)) return false
    if (testing === 'user' && !x.user_tested_at) return false
    if (when !== 'all') {
      const at = x.released_at || x.completed_at || ''
      const since = when === 'told' ? lastTold : new Date(Date.now() - +when * 86400000).toISOString()
      if (since && at < since) return false
    }
    const s = q.trim().toLowerCase()
    if (s && ![x.identifier, x.title, x.client_name, x.requested_user, x.assignee_id ? personName(app.person(x.assignee_id)) : '', x.user_tested_by ? personName(app.person(x.user_tested_by)) : '', x.project_name, x.version, x.epic_title, x.epic_identifier, x.flag].some(f => f?.toLowerCase().includes(s))) return false
    return true
  }, [client, req, owner, project, epic, testing, when, lastTold, q, app])

  if (err) return <div className="rel-page"><div className="callout danger" role="alert"><Icon name="alert" size={15} /><span>{/404|not found/i.test(err) ? 'This workspace has no Releases yet: it needs Pocket Projects 0.65 or newer.' : err}</span><button type="button" className="btn sm" onClick={load}>Retry</button></div></div>
  if (!v) return <Loading />

  const userTesting = (v.settings.testers || []).length > 0
  const flagsOn = !!v.flags
  const tests: Record<string, TestInfo> = v.tests || {}
  const lists: Record<ListView, ShipRow[]> = { ready: v.ready, flag: v.flag_off || [], test: v.to_test || [], next: v.next || [], waiting: v.waiting, told: v.told }
  const pending = v.pending
  const last = v.releases[0]
  const all = [...v.ready, ...(v.next || []), ...v.waiting, ...v.told, ...(v.flag_off || []), ...(v.to_test || [])]
  const byId = new Map(all.map(x => [x.id, x]))
  const filterCount = [client, req !== 'all', owner, project, epic, testing !== 'all', when !== 'all'].filter(Boolean).length
  const filtered = filterCount > 0 || !!q.trim()
  const testsDone = (x: ShipRow) => !!x.tested_at && (!userTesting || !!x.no_user_test || !!x.user_tested_at)
  const soon = (v.to_test || []).filter(x => tests[x.id]?.soon || tests[x.id]?.late).length
  const projects = [...new Map(all.filter(x => x.project_id).map(x => [x.project_id!, x.project_name])).entries()].sort((a, b) => a[1].localeCompare(b[1]))
  const nextTesting = (v.next || []).filter(x => tests[x.id])
  const testingEpics = v.testing_epics || []

  const tick = async (x: ShipRow, body: { tested?: boolean; told?: boolean; no_release?: boolean; user_tested?: boolean; handed_over?: boolean }, ok: string) => {
    setBusy(x.id)
    try {
      await putIssueRelease(x.id, body)
      emitChange({ kind: 'issue', team_ids: [team.id], ids: [x.id] })
      toast(ok, 'ok', { label: 'Undo', run: async () => { await putIssueRelease(x.id, Object.fromEntries(Object.entries(body).map(([k, b]) => [k, !b]))); load() } })
      load()
    } catch (e) { toast(errMsg(e), 'err') } finally { setBusy(0) }
  }
  const handOverEpic = async (e: { id: number; identifier: string; done?: number }) => {
    try {
      await putIssueRelease(e.id, { handed_over: true })
      toast(`${e.identifier} is in user testing: ${e.done || 0} ${e.done === 1 ? 'issue' : 'issues'} on the testers’ list`, 'ok', { label: 'Undo', run: async () => { await putIssueRelease(e.id, { handed_over: false }); load() } })
      load()
    } catch (err) { toast(errMsg(err), 'err') }
  }
  const tellAll = async (r: ReleaseInfo) => {
    setBusy(-r.id)
    try {
      const res = await api.post<{ told: number; untested: number }>(`${V1}/teams/${team.key}/releases/${r.id}/told`)
      toast(`${res.told} issue${res.told === 1 ? '' : 's'} in ${r.version} marked as announced${res.untested ? ` · ${res.untested} not tested yet, left open` : ''}`)
      load()
    } catch (e) { toast(errMsg(e), 'err') } finally { setBusy(0) }
  }
  const check = async () => {
    setBusy(-1)
    try { const r = await api.post<{ found: number }>(`${V1}/teams/${team.key}/releases/check`); toast(r.found ? `Found ${r.found} new release${r.found === 1 ? '' : 's'}` : 'No new release on GitHub'); load() }
    catch (e) { toast(errMsg(e), 'err') } finally { setBusy(0) }
  }
  const repost = async (r: ReleaseInfo) => {
    setBusy(-r.id)
    try { await api.post(`${V1}/teams/${team.key}/releases/${r.id}/slack`); toast(`Posted ${r.version} in ${v.slack_channel || 'Slack'}`); load() }
    catch (e) { toast(errMsg(e), 'err') } finally { setBusy(0) }
  }

  // A user tester (Team settings → Releases) records their own test on any
  // change; everyone else who can test records the team's test.
  const testAction = (x: ShipRow) => {
    if (x.sub_total) { // tested once its parts are: open it to test the done ones
      const open = x.sub_open || []
      const tested = !x.tested_at ? x.sub_tested : userTesting && !x.user_tested_at ? (x.sub_user_tested || 0) : x.sub_total
      const left = Math.max(0, x.sub_total - tested - open.length) // done parts still to test
      const may = x.tested_at ? v.can_user_test : v.can_test
      if (left && may) return <Link className="btn" to={`/issue/${x.identifier}`} title="It counts as tested once its sub-issues are: test them on the issue page">
        <Icon name="git-branch" size={14} />Test its {left === 1 ? 'part' : `${left} parts`}</Link>
      if (open.length && tested < x.sub_total) return <span className="rel-waits" title={`It counts as tested once its sub-issues are, and ${open.length === 1 ? 'this one isn’t' : 'these aren’t'} done yet:\n${open.map(o => `${o.identifier} ${o.title} (${o.state_name})`).join('\n')}`}>
        <Icon name="git-branch" size={14} />Waits for <Link to={`/issue/${open[0].identifier}`}>{open[0].identifier}</Link> ({open[0].state_name}){open.length > 1 && ` +${open.length - 1}`}</span>
      return null
    }
    const user = userTesting && v.can_user_test && !x.user_tested_at && !x.no_user_test
    if (!user && (x.tested_at || !v.can_test)) return null
    const label = user ? 'Mark user tested' : userTesting ? 'Mark engineer tested' : 'Mark as tested'
    return <button type="button" className="btn" disabled={busy === x.id} aria-label={`${label} for ${x.identifier}`}
      title={user ? 'Records that you tried it as a user tester' : undefined}
      onClick={() => tick(x, user ? { user_tested: true } : { tested: true }, user ? `${x.identifier}: your user test is recorded` : `${x.identifier} marked as tested`)}>
      {busy === x.id ? <Spinner size={13} /> : <Icon name="check" size={14} />}{label}
    </button>
  }
  /** Who tested it so far: the team's test and, with user testers, theirs. */
  const testState = (x: ShipRow) => {
    const who = (id?: number | null, from?: string) => from ? 'all parts' : id ? firstName(app.person(id)) : ''
    const eng = x.tested_ci ? 'checks' : who(x.tested_by, x.tested_from)
    const team = x.tested_at
      ? <span className="rel-ok" title={`Engineer tested${x.tested_ci ? ' (its checks passed)' : ''} · ${relDay(x.tested_at)}`}><Icon name="check" size={13} />{userTesting ? 'Engineer' : 'Tested'}{eng && ` · ${eng}`}</span>
      : x.handed_over_at && userTesting ? <span className="muted" title={`Handed over to the user testers ${relDay(x.handed_over_at)}${x.handed_from === 'epic' ? ' with its epic' : ''}`}>Handed over{x.handed_from === 'epic' ? ' with epic' : ''}</span>
      : <span className="rel-wait">{x.sub_total ? `${x.sub_tested} of ${x.sub_total} parts tested` : userTesting ? 'Needs engineer test' : 'Needs testing'}</span>
    if (!userTesting) return team
    if (x.no_user_test) return <>{team}<span className="muted xsmall" title="Its epic goes without user testing: the engineer's test is enough">No user test</span></>
    const user = x.user_tested_at
      ? <span className="rel-ok rel-user-ok" title={`User tested · ${relDay(x.user_tested_at)}`}><Icon name="users" size={13} />User · {who(x.user_tested_by, x.user_tested_from) || 'tested'}</span>
      : <span className="rel-wait">{x.sub_total && x.sub_user_tested ? `${x.sub_user_tested} of ${x.sub_total} user-tested` : 'Needs user test'}</span>
    return <>{team}{user}</>
  }
  const testDetails = (x: ShipRow, user = false) => {
    const at = user ? x.user_tested_at : x.tested_at
    const from = user ? x.user_tested_from : x.tested_from
    const tester = app.person((user ? x.user_tested_by : x.tested_by) ?? null)
    if (at) return <span className="rel-ok"><Icon name="check" size={13} />
      {from ? 'All sub-issues' : !user && x.tested_ci ? 'Its checks passed' : tester ? firstName(tester) : 'Tested'} · {relDay(at)}</span>
    if (x.sub_total) return `${user ? x.sub_user_tested || 0 : x.sub_tested} of ${x.sub_total} sub-issues tested`
    if (!user) return 'Needs testing'
    if (!x.tested_at && !x.handed_over_at) return 'After the engineer test or a hand-over'
    const t = tests[x.id]
    if (!t) return 'Pending'
    if (t.not_started) return <span className="rel-test-date" title={`Handed over early. The ${t.days} test days start when an engineer marks it tested.`}><Icon name="calendar" size={15} />Days start at engineer test</span>
    return <span className={`rel-test-date ${t.late ? 'late' : ''}`}>
      <Icon name="calendar" size={15} />
      {t.late ? `Was due ${dueDate(t)}` : `Due ${dueDate(t)} · Day ${t.day} of ${t.days}`}
    </span>
  }
  const flagCell = (x: ShipRow) => {
    const can = v.can_test
    const open = (e: React.MouseEvent<HTMLButtonElement>) => { e.stopPropagation(); if (can) setFlagEdit({ row: x, at: rectOf(e.currentTarget) }) }
    if (!x.flag) return <button type="button" className={`rel-val ${x.flag_from === 'none' ? '' : 'is-empty'}`} disabled={!can} onClick={open} title={x.flag_from === 'none' ? 'Set by hand: it sits behind no flag' : 'No flag found for it'}>
      {can && x.flag_from !== 'none' && <Icon name="plus" size={14} />}
      <span className="ellipsis">{x.flag_from === 'none' ? 'No flag' : can ? 'Add flag' : 'None found'}</span></button>
    const st = x.flag_state
    const envs = st ? Object.entries(st.envs).map(([e, val]) => `${e}: ${val}`).join(' · ') : ''
    return <button type="button" className="rel-val rel-flag-val" disabled={!can} onClick={open} title={`${x.flag} — ${flagFromWords(x.flag_from)}${envs ? `\n${envs}` : ''}`}>
      <span className={`rel-flag-dot ${st?.prod || 'unset'}`} /><span className="rel-flag-name ellipsis">{x.flag}</span>
      <span className={`rel-flag-st ${st?.prod || 'unset'}`}>{st?.prod === 'on' ? 'On' : st?.prod === 'off' ? 'Off' : st?.prod === 'partial' ? 'Partly' : '?'}</span></button>
  }
  /** The row's feature flag: its name and whether it is on in production, or No flag. */
  const flagChip = (x: ShipRow) => {
    const st = x.flag_state
    const can = v.can_test
    const open = (e: React.MouseEvent<HTMLButtonElement>) => { e.stopPropagation(); if (can) setFlagEdit({ row: x, at: rectOf(e.currentTarget) }) }
    const envs = st ? Object.entries(st.envs).map(([e, val]) => `${e}: ${val}`).join(' · ') : ''
    const said = x.flag_from === 'none' || x.flag_from === 'pr-none' // known to have none, not just none found
    if (!x.flag) return <button type="button" className={`rel-chip rel-flag-chip ${said ? '' : 'is-empty'}`} disabled={!can} onClick={open}
      title={x.flag_from === 'none' ? 'Set by hand: it sits behind no flag' : x.flag_from === 'pr-none' ? 'Its pull request says: Feature flag: none' : can ? 'No flag found in its pull requests: set one, or write “Feature flag: NAME” or “Feature flag: none” in the pull request' : 'No flag found in its pull requests'}>
      <Icon name="flag" size={12} />No flag</button>
    return <button type="button" className="rel-chip rel-flag-chip" disabled={!can} onClick={open}
      title={`${x.flag} — ${flagFromWords(x.flag_from)}${envs ? `\n${envs}` : ''}`}>
      <span className={`rel-flag-dot ${st?.prod || 'unset'}`} /><span className="rel-flag-name ellipsis">{x.flag}</span>
      <span className={`rel-flag-st ${st?.prod || 'unset'}`}>{st?.prod === 'on' ? 'On in prod' : st?.prod === 'off' ? 'Off in prod' : st?.prod === 'partial' ? 'Partly on' : 'Missing in prod (off)'}</span></button>
  }
  const noRelease = (x: ShipRow) => tick(x, { no_release: true }, `${x.identifier} needs no release`)
  const releasedCell = (x: ShipRow) => {
    if (x.next && x.more_since) return <span className="rel-next" title={`Live in ${x.more_since} already; more of it was merged on ${pending?.branch || 'development'} since and goes out with the next push`}><Icon name="git-branch" size={12} /><span className="ellipsis">Update to {x.more_since}</span></span>
    if (x.release_id) return <span className="rel-ok" title={x.released_from ? 'All its sub-issues are live' : undefined}><Icon name="check" size={12} /><span className="ellipsis">{x.version} · {relDay(x.released_at)}</span></span>
    if (x.next) return <span className="rel-next" title={`Merged on ${pending?.branch || 'development'}: goes out with the next push`}><Icon name="git-branch" size={12} />Next release</span>
    const lost = !pending ? 'Not yet released' : x.prs ? 'Not in the next release' : 'No code linked'
    const why = x.prs ? `Its pull request is not among those merged on ${pending?.branch || 'development'} since ${pending?.base || 'the last release'}` : 'No pull request is linked to it, so no release can carry it'
    return <span className="rel-lost" onClick={e => e.stopPropagation()}>
      <span className={pending ? 'rel-wait' : 'muted'} title={pending ? why : undefined}>{x.sub_total && x.sub_released ? `${x.sub_released}/${x.sub_total} live` : lost}</span>
      {v.can_test && pending && <MenuButton label={`What to do with ${x.identifier}`} className="btn ghost icon-only sm rel-more" width={220} items={[
        { label: 'Link its pull request…', icon: 'git-pr', onSelect: () => setLinkPR(x) },
        { label: 'No release needed', icon: 'check-circle', onSelect: () => noRelease(x) },
      ]}><Icon name="more" size={14} /></MenuButton>}
    </span>
  }
  const recordAnnouncement = (x: ShipRow) => {
    const run = () => tick(x, { told: true }, `${x.identifier} marked as announced`)
    if (x.flag && x.flag_state?.prod !== 'on') {
      setConfirm({
        title: `Mark ${x.identifier} as announced?`, label: 'Mark as announced', run,
        message: 'Some users may not have access. Only mark this change if you’ve already told the intended audience. This won’t send a message.',
      })
    } else run()
  }
  /** The issue's newest UI test (it ticks nothing: Engineer tested stays a person's or the checks'). */
  const uiTestChip = (x: ShipRow) => {
    const t = x.ui_test
    if (!t) return null
    const mark = t.outcome === 'passed' ? '✓' : t.outcome === 'look' ? '!' : t.outcome === 'failed' ? '✗' : '–'
    return <a className={`rel-uitest ${t.outcome}`} href={`${V1}/issues/${x.id}/deploy/${t.deploy_id}/report`} target="_blank" rel="noreferrer"
      title={`UI test: ${t.label}${t.reason ? ` — ${t.reason}` : ''}${t.finished_at ? ` · ${relDay(t.finished_at)}` : ''}\nOpen the report`}>UI test {mark}</a>
  }
  /** Its "How to test": opens the row, where the steps are. */
  const stepsChip = (x: ShipRow) => {
    if (x.test_steps === 'ready') return <button type="button" className="rel-chip rel-steps-chip" aria-expanded={details === x.id} onClick={() => setDetails(details === x.id ? 0 : x.id)}
      title="The steps to test it: where to go, what to do, what you should see"><Icon name="checklist" size={12} />How to test</button>
    if (x.test_steps === 'writing') return <span className="rel-chip rel-steps-chip writing" title="Pocket AI is writing the test steps; a few minutes"><span className="ts-pulse" />Writing test steps…</span>
    if (v.steps && shown === 'test' && !x.sub_total) return <button type="button" className="rel-chip rel-steps-chip none" onClick={() => setDetails(details === x.id ? 0 : x.id)}
      title={x.test_steps === 'failed' ? 'Pocket AI could not write the test steps: open the row to try again or write them by hand' : 'Nobody wrote test steps yet: open the row to have them written'}>
      <Icon name="checklist" size={12} />{x.test_steps === 'failed' ? 'Test steps failed' : 'No test steps yet'}</button>
    return null
  }
  const announce = (x: ShipRow) => (
    <button type="button" className="btn rel-announce" disabled={busy === x.id}
      aria-label={`Mark as announced for ${x.identifier}`}
      onClick={() => recordAnnouncement(x)}>
      <Icon name="check" size={15} />Mark as announced
    </button>
  )
  const status = (x: ShipRow) => {
    const t = tests[x.id]
    if (shown === 'told') return <span className="rel-ok"><Icon name="check-circle" size={15} />Announced {relDay(x.told_at)}</span>
    if (shown === 'test' && t) return <TestDeadline test={t} />
    if (shown === 'next' || shown === 'waiting') return <>
      {testState(x)}
      {shown === 'waiting' && !x.release_id && <span>{x.sub_total && x.sub_released ? `${x.sub_released} of ${x.sub_total} parts released` : 'No release found'}</span>}
      {x.next && x.more_since && <span className="muted">Update to {x.more_since}</span>}
    </>
    if (x.flag_state?.prod === 'off') return <span>Hidden from users</span>
    if (x.flag_state?.prod === 'partial') return <span className="rel-wait">Available to some users</span>
    if (x.flag && x.flag_state?.prod !== 'on') return <span className="rel-wait">Check availability</span>
    return <span className="rel-ok"><Icon name="check-circle" size={15} />Released {relDay(x.released_at)}</span>
  }
  const historyStatus = (x: ShipRow) => {
    if (x.told_at) return <span className="rel-ok xsmall"><Icon name="check" size={12} />Announced</span>
    if (!testsDone(x)) return <span className="rel-wait xsmall">{x.tested_at ? 'Needs user test' : userTesting ? 'Needs engineer test' : 'Needs testing'}</span>
    if (x.flag_state?.prod === 'off') return <span className="rel-wait xsmall">Hidden</span>
    if (x.flag && x.flag_state?.prod !== 'on') return <span className="rel-wait xsmall">Check access</span>
    return <span className="rel-ready xsmall">Ready</span>
  }
  const rowOf = (x: ShipRow) => {
    const p = app.person(x.assignee_id)
    const expanded = details === x.id
    const requester = requestedLabel(x)
    const action = shown === 'ready' && v.can_tell ? announce(x) : testAction(x)
    return (
      <article key={x.id} className={`rel-change ${shown === 'next' && !testsDone(x) ? 'rel-untested' : ''}`} data-pocket-ask>
        <div className="rel-summary">
          <div className="rel-subject">
            <Link to={`/issue/${x.identifier}`}>{x.title}</Link>
            <div className="rel-where">
              <span>{x.identifier}</span>
              {x.next && x.state_type !== 'completed' && <span className="rel-state">{x.state_name || 'In progress'}</span>}
              <span className="rel-chip rel-owner" title="Owner">{p ? <><PersonAvatar person={p} size={16} />{personName(p)}</> : <span className="faint">No owner</span>}</span>
              {x.project_name && group !== 'project' && <span className="rel-chip"><Icon name="target" size={12} />{x.project_name}</span>}
              {x.epic_title && group !== 'epic' && <span className="rel-chip" title={x.epic_identifier}><Icon name="epic" size={12} />{x.epic_title}</span>}
              {flagsOn && flagChip(x)}
              {uiTestChip(x)}
              {stepsChip(x)}
            </div>
          </div>
          <div className="rel-status">{status(x)}</div>
          {action && <div className="rel-action">{action}</div>}
          <button type="button" className="btn ghost icon-only rel-expand" aria-expanded={expanded}
            aria-label={`Details for ${x.identifier}`} title="Change details" onClick={() => setDetails(expanded ? 0 : x.id)}>
            <Icon name={expanded ? 'chevron-up' : 'chevron-down'} size={17} />
          </button>
        </div>
        {expanded && v.steps && !x.sub_total && (x.test_steps || shown === 'test') && <div className="rel-steps"><RowTestSteps issue={{ id: x.id, identifier: x.identifier, team_id: team.id }} canEdit={v.can_test} /></div>}
        {expanded && <div className="rel-details">
          <dl>
            <div><dt>Owner</dt><dd>{p && <PersonAvatar person={p} size={20} />}{personName(p)}</dd></div>
            <div><dt>Requested by</dt><dd>
              <button type="button" className={`rel-val ${requester ? '' : 'is-empty'}`} disabled={!v.can_test}
                onClick={e => setEdit({ row: x, at: rectOf(e.currentTarget) })}>
                {v.can_test && !requester && <Icon name="plus" size={14} />}
                {requester || (v.can_test ? 'Add requester' : 'Unknown')}
                {v.can_test && requester && <Icon name="edit" size={13} />}
              </button>
            </dd></div>
          </dl>
          <dl>
            <div><dt>{userTesting ? 'Engineer tested' : 'Testing'}</dt><dd>{testDetails(x)}
              {!x.tested_at && !x.sub_total && v.can_test && userTesting && v.can_user_test && !x.user_tested_at &&
                <button type="button" className="btn sm rel-btn" disabled={busy === x.id} onClick={() => tick(x, { tested: true }, `${x.identifier} marked as tested`)}><Icon name="check" size={12} />Mark engineer tested</button>}
            </dd></div>
            {userTesting && <div><dt>User tested</dt><dd>{x.no_user_test ? <span className="muted">Not needed: its epic goes without user testing</span> : testDetails(x, true)}</dd></div>}
            {userTesting && !x.user_tested_at && !x.sub_total && (x.handed_over_at || (!x.tested_at && v.can_test)) && <div><dt>Handed over</dt><dd>
              {x.handed_over_at ? <>{x.handed_from === 'epic' ? `With its epic ${x.epic_identifier || ''}` : personName(app.person(x.handed_over_by || null))} · {relDay(x.handed_over_at)}
                {v.can_test && x.handed_from !== 'epic' && <button type="button" className="btn ghost sm rel-btn" disabled={busy === x.id} onClick={() => tick(x, { handed_over: false }, `${x.identifier} taken back from user testing`)}>Take back</button>}</>
                : <button type="button" className="btn sm rel-btn" disabled={busy === x.id} title="Goes to the user testers’ To test list now, before the engineer’s test"
                  onClick={() => tick(x, { handed_over: true }, `${x.identifier} handed over to the user testers`)}><Icon name="users" size={12} />Hand over to user testing</button>}
            </dd></div>}
          </dl>
          <dl>
            <div><dt>Release</dt><dd>{releasedCell(x)}</dd></div>
            {flagsOn && <div><dt>Feature flag</dt><dd>{flagCell(x)}</dd>
              {x.flag_state && Object.entries(x.flag_state.envs).map(([name, value]) => <dd key={name}>{name} · <span className={`rel-flag-st ${value}`}>{flagWord(value)}</span></dd>)}
            </div>}
          </dl>
          {x.told_at && <dl className="rel-shared"><div><dt>Announced</dt><dd>{x.told_by ? personName(app.person(x.told_by)) : 'Before tracking began'} · {relDay(x.told_at)}</dd></div></dl>}
          {!x.told_at && testsDone(x) && x.release_id && shown !== 'ready' && v.can_tell &&
            <dl className="rel-shared"><div><dt>Already shared with users?</dt><dd>{announce(x)}</dd></div></dl>}
        </div>}
      </article>
    )
  }
  const groups = (list: ShipRow[]): { key: string; label: React.ReactNode; rows: ShipRow[] }[] => {
    if (group === 'none') return [{ key: 'all', label: null, rows: list }]
    const m = new Map<string, { key: string; label: React.ReactNode; rows: ShipRow[]; sort: string }>()
    for (const x of list) {
      if (group === 'flag') { // by feature flag: what users will (not) see
        const key = x.flag || ''
        const st = x.flag_state?.prod || 'unset'
        if (!m.has(key)) m.set(key, { key, sort: key ? `${st === 'on' ? 1 : 0}${key}` : '￿',
          label: key ? <><span className={`rel-flag-dot ${st}`} /><code className="rel-flag-name">{key}</code>
            <span className={`rel-flag-st ${st}`}>{st === 'on' ? 'On in production' : st === 'off' ? 'Off in production: users won’t see these' : st === 'partial' ? 'Partly on in production' : 'Missing in production (off): users won’t see these'}</span></>
            : <span className="muted">No flag: users get these with the release</span>, rows: [] })
        m.get(key)!.rows.push(x)
        continue
      }
      const key = group === 'project' ? String(x.project_id || 0) : String(x.epic_id || 0)
      const name = group === 'project' ? (x.project_name || '') : (x.epic_title || '')
      if (!m.has(key)) m.set(key, { key, sort: name ? name.toLowerCase() : '￿',
        label: name ? <><Icon name={group === 'project' ? 'target' : 'epic'} size={13} />{group === 'epic' && <span className="rel-id">{x.epic_identifier}</span>}{name}</> : <span className="muted">{group === 'project' ? 'No project' : 'No epic'}</span>, rows: [] })
      m.get(key)!.rows.push(x)
    }
    return [...m.values()].sort((a, b) => a.sort.localeCompare(b.sort))
  }
  const people = app.people.filter(pp => team.members?.some(m => m.id === pp.id))
  const views: { value: View; label: string; icon: string; hint?: string }[] = [
    { value: 'ready', label: 'Ready to announce', icon: 'bell' },
    { value: 'test', label: 'User testing', icon: 'users', hint: soon ? `${soon} due soon or overdue` : '' },
    { value: 'next', label: 'Next release', icon: 'package', hint: pending?.error ? 'Couldn’t check for updates' : v.next_untested ? `${v.next_untested} ${v.next_untested === 1 ? 'needs' : 'need'} testing` : '' },
    { value: 'flag', label: 'Hidden from users', icon: 'eye-off' },
    { value: 'waiting', label: 'Needs attention', icon: 'clock' },
    { value: 'told', label: 'Announced', icon: 'check-circle' },
    { value: 'history', label: 'Release history', icon: 'logbook' },
    { value: 'flags', label: 'Feature flags', icon: 'flag', hint: flags?.envs.some(e => e.error) ? 'Couldn’t check availability' : '' },
  ]
  const available = views.filter(({ value }) => {
    if (value === 'flag' || value === 'flags') return flagsOn
    if (value === 'test') return userTesting
    if (value === 'next') return !!pending
    return true
  })
  const current = available.find(o => o.value === asked) || available[0]
  const shown = current.value
  const untestedNote = shown !== 'next' || !v.next_untested ? '' : v.next_untested === lists.next.length ? ' · none tested' : ` · ${v.next_untested} not tested`
  const list = shown === 'history' || shown === 'flags' ? null : lists[shown]
  const rows = list?.filter(match) || []
  const empty: Record<ListView, string> = {
    ready: 'No changes are ready to announce right now.',
    flag: 'No tested changes are hidden from users.',
    test: 'No changes are waiting for user testing.',
    next: 'No changes are scheduled for the next release yet.',
    waiting: 'No changes need attention right now.',
    told: 'Changes will appear here when someone marks them as announced.',
  }
  const guidance: Record<ListView, string> = {
    ready: v.can_tell
      ? 'Mark each change after you tell users about it. This records the announcement without sending a message.'
      : 'These changes have been tested and released. A team announcer can mark them as announced.',
    flag: 'These changes passed testing, but users can’t see them yet. Ask the team to turn them on before announcing them.',
    test: `Engineer tested or handed over to the user testers. They have ${v.settings.test_days || 7} ${v.settings.test_days === 1 ? 'day' : 'days'} to try each one and get a reminder the day before the last day.`,
    next: v.next_untested
      ? `${v.next_untested} of ${lists.next.length} ${lists.next.length === 1 ? 'change' : 'changes'} still ${v.next_untested === 1 ? 'needs' : 'need'} testing before the next release.`
      : 'These changes are planned for the next release.',
    waiting: 'These changes still need testing or a release. Open the details to see what’s missing.',
    told: 'These changes have been marked as announced.' + (v.told.length >= 300 ? ' Showing the latest 300.' : ''),
  }
  const options = available.map(o => ({
    ...o, icon: <Icon name={o.icon} size={16} />, description: o.hint,
    hint: o.value === 'history' || o.value === 'flags' ? undefined : o.value === 'next' && v.next_untested ? `${lists.next.length} · ${v.next_untested} not tested` : String(lists[o.value].length),
  }))
  const reset = () => { setClient(0); setReq('all'); setOwner(0); setProject(0); setEpic(0); setTesting('all'); setWhen('all'); setQ('') }
  return (
    <div className="rel-layout">
      <ReleaseNavigation options={options} current={shown} onChange={setView} />
      <div className="rel-page scroll-area" ref={page}><div className="rel-content">
        <header className="rel-heading">
          <h2 className="rel-title">{current.label}{list && <span className="rel-count">{list.length}{untestedNote}</span>}</h2>
          <Select className="rel-view" value={shown} onChange={setView} options={options} label="Release view" width={288}
            renderValue={option => <>{option?.icon}<span>{current.label}</span>{list && <span className="rel-count">{list.length}{untestedNote}</span>}</>} />
          {list && (
            <div className="rel-tools">
              <label className="rel-find"><Icon name="search" size={15} />
                <input type="search" value={q} onChange={e => setQ(e.target.value)} placeholder="Search changes" aria-label="Search changes" title="Search by title, ID, person, project, version or flag" />
              </label>
              <button type="button" className="btn" aria-expanded={filtersOpen} onClick={() => setFiltersOpen(o => !o)}>
                <Icon name="filter" size={15} />Filters{filterCount > 0 && ` (${filterCount})`}
              </button>
            </div>
          )}
          {shown === 'history' && v.can_test && v.settings.repo && <button type="button" className="btn ghost sm rel-btn" disabled={busy === -1} onClick={check} title={`Ask GitHub for new releases of ${v.settings.repo} now (it is also asked every few minutes)`}>{busy === -1 ? <Spinner size={11} /> : <Icon name="refresh" size={12} />}Check for releases</button>}
          {v.can_admin && <Link className="btn ghost icon-only" aria-label="Release settings" title="Release settings"
            to={`/team/${team.key}/settings/releases`}><Icon name="settings" size={17} /></Link>}
        </header>
        {(testingEpics.length > 0 || nextTesting.length > 0) && <div className={`callout ${nextTesting.length ? 'warn' : 'info'} rel-testing`} role="status"><Icon name={nextTesting.length ? 'alert-triangle' : 'info'} size={16} /><div>
          <strong>{nextTesting.length ? 'User testing running – check before pushing.' : 'User testing running – nothing in the next push waits for it.'}</strong>
          <ul className="rel-testing-list">
            {nextTesting.map(x => { const t = tests[x.id]; return <li key={x.id}>
              <Link to={`/issue/${x.identifier}`}>{x.identifier}</Link> {x.title} is in the <strong>next push</strong> and still in user testing
              {t && (t.not_started ? <> (handed over early; its {t.days} days start at the engineer test)</> : <> (day {Math.min(t.day, t.days)} of {t.days}, {t.late ? <span className="rel-late">{lateWords(t)}</span> : `test by ${dueDate(t)}`})</>)}.
            </li> })}
            {testingEpics.map(e => {
              const rows = (v.to_test || []).filter(x => x.epic_id === e.id)
              const live = rows.filter(x => x.release_id).length
              const lateRow = rows.map(x => tests[x.id]).filter(t => t?.late).sort((a, b) => b.day - a.day)[0]
              return <li key={e.id}>
                Epic <Link to={`/issue/${e.identifier}`}>{e.identifier} {e.title}</Link>: {e.waiting} {e.waiting === 1 ? 'change waits' : 'changes wait'} for a user test
                {live === e.waiting ? (e.waiting === 1 ? ', already live' : ', all already live') : live > 0 ? `, ${live} already live` : ''}
                {e.next > 0 ? `, ${e.next} in the next push` : ''}
                {lateRow && <>, <span className="rel-late">{lateWords(lateRow)}</span></>}.
              </li>
            })}
          </ul>
          {shown !== 'test' && <button type="button" className="link-btn" onClick={() => setView('test')}>View user testing</button>}
        </div></div>}
        {v.pages && shown !== 'next' && <PagesWaiting pages={v.pages} onView={() => setView('next')} />}
        {shown !== 'history' && shown !== 'flags' && <>
          <p className="rel-guide">{guidance[shown]}</p>
          {shown === 'next' && v.pages && <PageChangesPanel team={team} pages={v.pages} canAdmin={v.can_admin} approvers={v.settings.page_approvers || []} onChanged={load} />}
          {shown === 'test' && v.can_test && (v.epics || []).length > 0 && <div className="rel-handover">
            <button type="button" className="btn sm" onClick={() => setHandOver(true)}><Icon name="users" size={14} />Hand over an epic…</button>
            <span className="muted small">Sends all the epic’s done issues to the testers’ list at once.</span>
          </div>}
          {shown === 'next' && pending?.error && <div className="callout danger">{pending.error}</div>}
          {filtersOpen && <div className="rel-filters">
            <Select size="sm" className="inline" value={project} onChange={setProject} label="Project" searchable
              options={[{ value: 0, label: 'Project: all' }, ...projects.map(([id, name]) => ({ value: id, label: name })), { value: -1, label: 'No project' }]} />
            <Select size="sm" className="inline" value={epic} onChange={setEpic} label="Epic" searchable
              options={[{ value: 0, label: 'Epic: all' }, ...(v.epics || []).map(e => ({ value: e.id, label: `${e.identifier} ${e.title}` })), { value: -1, label: 'No epic' }]} />
            <Select size="sm" className="inline" value={client} onChange={setClient} label="Client" searchable
              options={[{ value: 0, label: 'Client: all' }, ...v.clients.map(c => ({ value: c.id, label: c.name }))]} />
            <Select size="sm" className="inline" value={req} onChange={setReq} label="Requested by"
              options={[{ value: 'all', label: 'Requested by: all' }, { value: 'client', label: 'Clients' }, { value: 'internal', label: 'Internal' }, { value: 'none', label: 'Not set' }]} />
            <Select size="sm" className="inline" value={owner} onChange={setOwner} label="Owner" searchable
              options={[{ value: 0, label: 'Owner: all' }, ...people.map(pp => ({ value: pp.id, label: personName(pp) }))]} />
            <Select size="sm" className="inline" value={testing} onChange={setTesting} label="Testing"
              options={userTesting
                ? [{ value: 'all', label: 'Testing: all' }, { value: 'none', label: 'Not tested yet' }, { value: 'team', label: 'Engineer tested or handed over, waiting for users' }, { value: 'user', label: 'Tested by users' }]
                : [{ value: 'all', label: 'Testing: all' }, { value: 'none', label: 'Not tested' }, { value: 'team', label: 'Tested' }]} />
            <Select size="sm" className="inline" value={when} onChange={setWhen} label="Date"
              options={[{ value: 'all', label: 'Any date' }, ...(lastTold ? [{ value: 'told' as When, label: `Since last announcement on ${relDay(lastTold)}` }] : []), { value: '7', label: 'Last 7 days' }, { value: '30', label: 'Last 30 days' }]} />
            <Select size="sm" className="inline" value={group} onChange={setGroup} label="Group"
              options={[{ value: 'none', label: 'No grouping' }, { value: 'project', label: 'Group by project' }, { value: 'epic', label: 'Group by epic' }, ...(flagsOn ? [{ value: 'flag' as Group, label: 'Group by feature flag' }] : [])]} />
          </div>}
          {(filtered || group !== 'none') && <div className="rel-results">
            <span role="status">{filtered ? `${rows.length} of ${lists[shown].length} changes` : ''}{group !== 'none' && ` Grouped by ${group}`}</span>
            {filtered && <button type="button" className="link-btn" onClick={reset}>{q && !filterCount ? 'Clear search' : 'Clear filters'}</button>}
          </div>}
          {rows.length ? <div className="rel-list">
            {groups(rows).map(g => <section key={g.key}>
              {g.label && <h3 className="rel-group">{g.label}<span className="muted">{g.rows.length}</span></h3>}
              {g.rows.map(rowOf)}
            </section>)}
          </div> : !(shown === 'next' && pending?.error) && <div className="rel-empty">
            <Icon name={filtered ? 'search' : current.icon} size={22} />
            {filtered ? 'No changes match your search or filters.' : empty[shown]}
          </div>}

          {shown === 'next' && pending && pending.unlinked.length > 0 && <>
            <button type="button" className="rel-sub-toggle" onClick={() => setShowUnlinked(o => !o)} aria-expanded={showUnlinked}>
              <Icon name={showUnlinked ? 'chevron-down' : 'chevron-right'} size={12} />{pending.unlinked.length} merged pull request{pending.unlinked.length === 1 ? '' : 's'} without an issue
              <span className="muted"> · link changes users should hear about</span></button>
            {showUnlinked && <UnlinkedPRs team={team} repo={pending.repo} prs={pending.unlinked} canEdit={v.can_test} onChanged={load} />}
          </>}
        </>}
        {shown === 'flags' && flags && <FlagsPanel team={team} flags={flags} byId={byId} canRead={v.can_test} onRead={load} />}

        {shown === 'history' && <>
          <p className="rel-guide">Open a version to see its changes and announcements.</p>
          {!v.releases.length ? <Empty title="No releases yet" icon="package">The next release published on GitHub for {v.settings.repo || 'the production repository'} shows up here with the issues it carried.{v.can_admin && <> Past releases can be read in <Link to={`/team/${team.key}/settings/releases`}>Team settings → Releases</Link>.</>}</Empty> : (
            <div className="rel-table rel-hist" role="table">
              <div className="rel-tr rel-th" role="row"><span>Version</span><span>Released</span><span>Issues</span><span>Announced</span><span /></div>
              {v.releases.map(r => {
                const n = r.issue_ids.length
                const allTold = n > 0 && r.told === n
                const tested = r.issue_ids.map(id => byId.get(id)).filter((x): x is ShipRow => !!x && !x.told_at && testsDone(x))
                const restricted = tested.filter(x => x.flag && x.flag_state?.prod !== 'on').length
                const markAll = () => setConfirm({
                  title: `Mark ${tested.length} as announced?`, label: 'Mark as announced', run: () => tellAll(r),
                  message: `This marks all tested changes in ${r.version} as announced. It won’t send a message.${restricted ? ` Check who has access first. ${restricted} may be hidden from some or all users.` : ''}`,
                })
                const post = () => setConfirm({
                  title: r.slack_posted_at ? 'Post to Slack again?' : 'Post to Slack?', label: 'Post to Slack', run: () => repost(r),
                  message: `Send the release message for ${r.version} to ${v.slack_channel || 'the team’s Slack channel'}? This won’t mark changes as announced.`,
                })
                return (
                  <div key={r.id} className={`rel-hist-item ${open === r.id ? 'open' : ''}`}>
                    <div className="rel-tr" role="row" onClick={() => setOpen(o => o === r.id ? 0 : r.id)}>
                      <span className="rel-ver">
                        <button type="button" aria-expanded={open === r.id}><Icon name={open === r.id ? 'chevron-down' : 'chevron-right'} size={13} />{r.version}</button>
                        {r.url && <a href={r.url} target="_blank" rel="noreferrer" aria-label={`Open ${r.version} on GitHub`} onClick={e => e.stopPropagation()}><Icon name="external" size={13} /></a>}
                      </span>
                      <span>{relDateTime(r.published_at)}{r.imported && <span className="faint xsmall"> · imported</span>}</span>
                      <span>{n} issue{n === 1 ? '' : 's'}{r.unlinked > 0 && <span className="rel-wait xsmall" title="Merged pull requests that belong to no issue"> · {r.unlinked} PR{r.unlinked === 1 ? '' : 's'} without an issue</span>}{r.parts > 0 && <span className="muted xsmall"> + {r.parts} sub-issue{r.parts === 1 ? '' : 's'}</span>}{r.note && !n && <span className="muted xsmall" title={r.note}> · {r.note}</span>}</span>
                      <span data-label="Announced">{!n ? <span className="faint">—</span> : allTold ? <span className="rel-ok"><Icon name="check" size={12} />All{r.told_at ? ` · ${relDay(r.told_at)}` : ''}</span> : <span className="rel-wait">{r.told} of {n}</span>}</span>
                      <span className="rel-hist-act" onClick={e => e.stopPropagation()}>
                        {v.can_tell && tested.length > 0 && <button type="button" className="btn sm rel-btn" disabled={busy === -r.id} onClick={markAll}>{busy === -r.id ? <Spinner size={11} /> : <Icon name="check" size={12} />}Mark {tested.length} as announced</button>}
                        {v.can_admin && v.settings.slack_channel_id && <button type="button" className="btn ghost sm rel-btn" disabled={busy === -r.id} onClick={post} title={`Post this release in ${v.slack_channel}`}><Icon name="message" size={12} />{r.slack_posted_at ? 'Post to Slack again' : 'Post to Slack'}</button>}
                      </span>
                    </div>
                    {open === r.id && <div className="rel-hist-list">
                      {!n && <div className="muted small">{r.note || 'No issues of this team in it.'}</div>}
                      {r.unlinked > 0 && <ReleaseUnlinked team={team} release={r} canEdit={v.can_test} onChanged={load} />}
                      {r.issue_ids.map(id => { const x = byId.get(id); return x ? <Link key={id} to={`/issue/${x.identifier}`} className="rel-hist-row">
                        <span className="rel-id">{x.identifier}</span><span className="ellipsis grow">{x.title}</span>
                        {requestedLabel(x) && <span className="muted xsmall">{requestedLabel(x)}</span>}
                        {historyStatus(x)}
                      </Link> : null })}
                    </div>}
                  </div>
                )
              })}
            </div>
          )}
        </>}
        <footer className="rel-footer">
          {last && shown !== 'history' && <button type="button" className="rel-latest" onClick={() => setView('history')}>
            <Icon name="package" size={15} />Latest release <strong>{last.version}</strong> · {relDateTime(last.published_at)}<Icon name="chevron-right" size={13} />
          </button>}
          {last?.slack_posted_at && v.slack_channel && <span>Posted in {v.slack_channel}</span>}
          {last?.slack_error && <span className="danger-text">Slack error · {last.slack_error}</span>}
          {v.can_admin && (!v.settings.repo || !v.settings.slack_channel_id) && <Link to={`/team/${team.key}/settings/releases`}>
            {!v.settings.repo ? 'Connect GitHub to track releases' : 'Choose a Slack channel for release messages'}
          </Link>}
        </footer>
      </div></div>

      {confirm && <Confirm title={confirm.title} message={confirm.message} danger={false} confirmLabel={confirm.label}
        onCancel={() => setConfirm(null)} onConfirm={() => { setConfirm(null); confirm.run() }} />}
      {linkPR && <Prompt title={`Link the pull request of ${linkPR.identifier}`} placeholder={`Its number (e.g. 7418) or address`} button="Link" onClose={() => setLinkPR(null)}
        onDone={async val => {
          const x = linkPR; setLinkPR(null)
          const t = val.trim(), num = t.replace(/^#/, '')
          const url = /^\d+$/.test(num) ? `https://github.com/${v.settings.repo}/pull/${num}` : t
          try { await api.post(`${V1}/issues/${x.id}/pull-requests`, { url }); toast(`Linked to ${x.identifier}: the release that carries it marks it live`); load() } catch (e) { toast(errMsg(e), 'err') }
        }} />}
      {edit && <RequestedPopover anchor={edit.at} teamKey={team.key} ship={edit.row} clients={v.clients} onClose={() => setEdit(null)}
        onSave={async body => { const x = edit.row; setEdit(null); try { await putIssueRelease(x.id, body); load() } catch (e) { toast(errMsg(e), 'err') } }} />}
      {handOver && <HandOverDialog epics={v.epics || []} testDays={v.settings.test_days || 7} onClose={() => setHandOver(false)} onHandOver={handOverEpic}
        testers={(() => { const n = (v.settings.testers || []).map(id => personName(app.person(id)).split(' ')[0]); return n.length > 1 ? `${n.slice(0, -1).join(', ')} and ${n[n.length - 1]}` : n[0] || 'the testers' })()} />}
      {flagEdit && <FlagPopover anchor={flagEdit.at} ship={flagEdit.row} flags={(v.flags?.list || []).map(f => f.name)} onClose={() => setFlagEdit(null)}
        onSave={async body => { const x = flagEdit.row; setFlagEdit(null); try { await putIssueRelease(x.id, body); toast(body.flag_mode === 'set' ? `${x.identifier} sits behind ${body.flag}` : body.flag_mode === 'none' ? `${x.identifier}: no flag` : `${x.identifier}: flag found by itself`); load() } catch (e) { toast(errMsg(e), 'err') } }} />}
    </div>
  )
}

/** Merged pull requests without an issue: link one to its issue (live in its
 *  release, if it went out already), or ignore it (not for users). */
function UnlinkedPRs({ team, repo, prs, canEdit, onChanged }: { team: Team; repo: string; prs: RelPR[]; canEdit: boolean; onChanged: () => void }) {
  const { toast } = useToast()
  const [pick, setPick] = useState<{ pr: RelPR; at: Anchor } | null>(null)
  const [gone, setGone] = useState<number[]>([])
  const ignore = async (pr: RelPR) => {
    setGone(g => [...g, pr.number])
    try {
      await ignoreReleasePR(team.key, repo, pr, true)
      toast(`#${pr.number} ignored`, 'ok', { label: 'Undo', run: async () => { await ignoreReleasePR(team.key, repo, pr, false); setGone(g => g.filter(n => n !== pr.number)); onChanged() } })
      onChanged()
    } catch (e) { toast(errMsg(e), 'err'); setGone(g => g.filter(n => n !== pr.number)) }
  }
  return (
    <div className="rel-prs">
      {prs.filter(pr => !gone.includes(pr.number)).map(pr => (
        <div key={pr.number} className="rel-pr">
          <a href={pr.url} target="_blank" rel="noreferrer" className="rel-id">#{pr.number}</a>
          <span className="ellipsis grow" title={pr.title}>{pr.title || pr.branch}</span>
          <code className="muted xsmall ellipsis rel-pr-branch" title={pr.branch}>{pr.branch}</code>
          {canEdit && <>
            <button type="button" className="btn sm rel-btn" onClick={e => setPick({ pr, at: rectOf(e.currentTarget) })}><Icon name="link" size={12} />Link to issue</button>
            <button type="button" className="btn ghost sm rel-btn" onClick={() => ignore(pr)} title="Not something users hear about (CI, tests, refactoring…)">Ignore</button>
          </>}
        </div>
      ))}
      {pick && <IssueSearchPicker anchor={pick.at} teamId={team.id} title={`#${pick.pr.number} belongs to…`} onClose={() => setPick(null)}
        onPick={async is => {
          const pr = pick.pr; setPick(null)
          try {
            const r = await linkReleasePR(team.key, repo, pr, is.identifier)
            setGone(g => [...g, pr.number])
            toast(r.live_in ? `${is.identifier} is live in ${r.live_in}` : `#${pr.number} linked to ${is.identifier}`)
            onChanged()
          } catch (e) { toast(errMsg(e), 'err') }
        }} />}
    </div>
  )
}

/** A past release's pull requests without an issue (loaded when it is opened). */
function ReleaseUnlinked({ team, release, canEdit, onChanged }: { team: Team; release: ReleaseInfo; canEdit: boolean; onChanged: () => void }) {
  const [prs, setPrs] = useState<RelPR[] | null>(null)
  useEffect(() => { api.get<{ prs: RelPR[] }>(`${V1}/teams/${team.key}/releases/${release.id}/prs`).then(r => setPrs(r.prs)).catch(() => setPrs([])) }, [team.key, release.id, release.unlinked])
  if (!prs) return <Loading />
  const list = prs.filter(p => !p.issue_ids.length && !p.ignored)
  if (!list.length) return null
  return <div className="rel-hist-unlinked">
    <div className="muted xsmall">{list.length} pull request{list.length === 1 ? '' : 's'} without an issue</div>
    <UnlinkedPRs team={team} repo={release.repo} prs={list} canEdit={canEdit} onChanged={onChanged} />
  </div>
}
