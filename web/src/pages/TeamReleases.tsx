// A team's Releases tab: one list at a time, picked with the cards on top —
// Ready to announce (tested by the engineer and, when the team tests with
// users, by a user tester; live; flag on), Behind a flag (tested and live, but
// its flag is off in production), To test (a user tester's turn, with the
// days left), Next release (merged on development), Done, not ready and
// Already told — then the feature flags and the release history. Released
// comes from the production release itself; Tested and User tested are ticks;
// Users told is for the team's announcers only.
import { useCallback, useEffect, useMemo, useState } from 'react'
import { Link, useNavigate, useSearchParams } from 'react-router-dom'
import { api, V1 } from '../lib/api'
import { emitChange, useApp, useLive } from '../lib/app-context'
import type { Team } from '../lib/types'
import { daysSince, flagFromWords, ignoreReleasePR, linkReleasePR, putIssueRelease, relDateTime, relDay, requestedLabel, type FlagsView, type RelPR, type ReleaseInfo, type ReleasesView, type ShipRow, type TestInfo } from '../lib/releases'
import { IssueSearchPicker } from '../components/issues/IssueSearch'
import { Icon } from '../components/icons'
import { PersonAvatar, personName } from '../components/issue-bits'
import { FlagPopover, RequestedPopover } from '../components/issue/ReleaseBox'
import { Select } from '../components/Select'
import { Empty, errMsg, Loading, MenuButton, Prompt, rectOf, Segmented, Spinner, useToast, type Anchor } from '../components/ui'
import '../styles/releases.css'

type When = 'all' | 'told' | '7' | '30'
type View = 'ready' | 'flag' | 'test' | 'next' | 'waiting' | 'told'
type Group = 'none' | 'project' | 'epic'
const VIEWS: View[] = ['ready', 'flag', 'test', 'next', 'waiting', 'told']

const firstName = (p: Parameters<typeof personName>[0]) => personName(p).split(' ')[0]

export default function TeamReleases({ team }: { team: Team }) {
  const app = useApp()
  const navigate = useNavigate()
  const { toast } = useToast()
  const [search, setSearch] = useSearchParams()
  const [v, setV] = useState<ReleasesView | null>(null)
  const [err, setErr] = useState('')
  const [q, setQ] = useState('')
  const [client, setClient] = useState<number>(0)
  const [req, setReq] = useState<string>('all')
  const [owner, setOwner] = useState<number>(0)
  const [project, setProject] = useState<number>(0)
  const [epic, setEpic] = useState<number>(0)
  const [when, setWhen] = useState<When>('all')
  const [group, setGroup] = useState<Group>(() => (localStorage.getItem('rel-group') as Group) || 'none')
  const [busy, setBusy] = useState(0)
  const [edit, setEdit] = useState<{ row: ShipRow; at: Anchor } | null>(null)
  const [flagEdit, setFlagEdit] = useState<{ row: ShipRow; at: Anchor } | null>(null)
  const [open, setOpen] = useState<number>(0)
  const [showUnlinked, setShowUnlinked] = useState(false)
  const [linkPR, setLinkPR] = useState<ShipRow | null>(null)
  const asked = search.get('view') as View | null
  const [view, setViewState] = useState<View>(asked && VIEWS.includes(asked) ? asked : 'ready')
  const setView = (x: View) => {
    setViewState(x)
    const n = new URLSearchParams(search); if (x === 'ready') n.delete('view'); else n.set('view', x); setSearch(n, { replace: true })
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
    if (when !== 'all') {
      const at = x.released_at || x.completed_at || ''
      const since = when === 'told' ? lastTold : new Date(Date.now() - +when * 86400000).toISOString()
      if (since && at < since) return false
    }
    const s = q.trim().toLowerCase()
    if (s && ![x.identifier, x.title, x.client_name, x.requested_user, x.project_name, x.version, x.epic_title, x.epic_identifier, x.flag].some(f => f?.toLowerCase().includes(s))) return false
    return true
  }, [client, req, owner, project, epic, when, lastTold, q])

  if (err) return <div className="rel-page"><div className="callout danger"><Icon name="alert" size={15} /><span>{/404|not found/i.test(err) ? 'This workspace has no Releases yet: it needs Pocket Projects 0.65 or newer.' : err}</span></div></div>
  if (!v) return <Loading />

  const userTesting = (v.settings.testers || []).length > 0
  const flagsOn = !!v.flags
  const tests: Record<string, TestInfo> = v.tests || {}
  const lists: Record<View, ShipRow[]> = { ready: v.ready, flag: v.flag_off || [], test: v.to_test || [], next: v.next || [], waiting: v.waiting, told: v.told }
  const pending = v.pending
  const last = v.releases[0]
  const all = [...v.ready, ...(v.next || []), ...v.waiting, ...v.told, ...(v.flag_off || []), ...(v.to_test || [])]
  const byId = new Map(all.map(x => [x.id, x]))
  const filtered = !!(client || req !== 'all' || owner || project || epic || when !== 'all' || q.trim())
  const setupMissing = !v.settings.repo || !v.settings.slack_channel_id
  const testsDone = (x: ShipRow) => !!x.tested_at && (!userTesting || !!x.user_tested_at)
  const shown = view === 'flag' && !flagsOn ? 'ready' : view === 'test' && !userTesting ? 'ready' : view === 'next' && !pending ? 'ready' : view
  const rows = lists[shown].filter(match)
  const soon = (v.to_test || []).filter(x => tests[x.id]?.soon || tests[x.id]?.late).length
  const projects = [...new Map(all.filter(x => x.project_id).map(x => [x.project_id!, x.project_name])).entries()].sort((a, b) => a[1].localeCompare(b[1]))
  const nextTesting = (v.next || []).filter(x => tests[x.id])
  const testingEpics = [...new Set(nextTesting.map(x => x.epic_title).filter(Boolean))]

  const tick = async (x: ShipRow, body: { tested?: boolean; told?: boolean; no_release?: boolean; user_tested?: boolean }, ok: string) => {
    setBusy(x.id)
    try {
      await putIssueRelease(x.id, body)
      emitChange({ kind: 'issue', team_ids: [team.id], ids: [x.id] })
      toast(ok, 'ok', { label: 'Undo', run: async () => { await putIssueRelease(x.id, Object.fromEntries(Object.entries(body).map(([k, b]) => [k, !b]))); load() } })
      load()
    } catch (e) { toast(errMsg(e), 'err') } finally { setBusy(0) }
  }
  const tellAll = async (r: ReleaseInfo) => {
    setBusy(-r.id)
    try {
      const res = await api.post<{ told: number; untested: number }>(`${V1}/teams/${team.key}/releases/${r.id}/told`)
      toast(`${res.told} issue${res.told === 1 ? '' : 's'} of ${r.version} marked as told${res.untested ? ` · ${res.untested} not tested yet, left open` : ''}`)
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

  const testedCell = (x: ShipRow) => x.tested_at
    ? <span className="rel-ok" title={x.tested_from ? 'All its sub-issues are tested' : undefined}><Icon name="check" size={12} /><span className="ellipsis">{x.tested_from ? 'Sub-issues' : firstName(app.person(x.tested_by))} · {relDay(x.tested_at)}</span></span>
    : v.can_test && !x.sub_total
      ? <button type="button" className="btn sm rel-btn" disabled={busy === x.id} onClick={e => { e.stopPropagation(); tick(x, { tested: true }, `${x.identifier} marked as tested`) }}>{busy === x.id ? <Spinner size={11} /> : <Icon name="check" size={12} />}Mark tested</button>
      : <span className="rel-wait">{x.sub_total ? `${x.sub_tested}/${x.sub_total} sub-issues` : 'Waiting'}</span>
  const userCell = (x: ShipRow) => {
    if (x.user_tested_at) return <span className="rel-ok" title={x.user_tested_from ? 'All its sub-issues are tested by users' : undefined}><Icon name="check" size={12} /><span className="ellipsis">{x.user_tested_from ? 'Sub-issues' : firstName(app.person(x.user_tested_by || null))} · {relDay(x.user_tested_at)}</span></span>
    const t = tests[x.id]
    if (!x.tested_at || !t) return x.sub_total ? <span className="faint">{x.sub_user_tested || 0}/{x.sub_total} sub-issues</span> : <span className="faint" title="After the engineer’s test">—</span>
    const day = <span className={`rel-day ${t.late ? 'late' : t.soon ? 'soon' : ''}`} title={`Engineer tested ${relDay(t.since)}: users test it by ${relDay(t.due_by)}`}>{t.late ? `${t.day - t.days} day${t.day - t.days === 1 ? '' : 's'} late` : `Day ${t.day} of ${t.days}`}</span>
    if (v.can_user_test && !x.sub_total) return <span className="rel-user-cell">
      <button type="button" className="btn sm rel-btn" disabled={busy === x.id} onClick={e => { e.stopPropagation(); tick(x, { user_tested: true }, `${x.identifier} marked as tested by users`) }}>{busy === x.id ? <Spinner size={11} /> : <Icon name="check" size={12} />}Tested</button>{day}</span>
    return day
  }
  const flagCell = (x: ShipRow) => {
    const can = v.can_test
    const open = (e: React.MouseEvent<HTMLButtonElement>) => { e.stopPropagation(); if (can) setFlagEdit({ row: x, at: rectOf(e.currentTarget) }) }
    if (!x.flag) return <button type="button" className={`rel-val ${x.flag_from === 'none' ? '' : 'is-empty'}`} disabled={!can} onClick={open} title={x.flag_from === 'none' ? 'Set by hand: it sits behind no flag' : 'No flag found for it'}>
      <span className="ellipsis">{x.flag_from === 'none' ? 'No flag' : can ? 'Set…' : '—'}</span></button>
    const st = x.flag_state
    const envs = st ? Object.entries(st.envs).map(([e, val]) => `${e}: ${val}`).join(' · ') : ''
    return <button type="button" className="rel-val rel-flag-val" disabled={!can} onClick={open} title={`${x.flag} — ${flagFromWords(x.flag_from)}${envs ? `\n${envs}` : ''}`}>
      <span className={`rel-flag-dot ${st?.prod || 'unset'}`} /><span className="rel-flag-name ellipsis">{x.flag}</span>
      <span className={`rel-flag-st ${st?.prod || 'unset'}`}>{st?.prod === 'on' ? 'On' : st?.prod === 'off' ? 'Off' : st?.prod === 'partial' ? 'Partly' : '?'}</span></button>
  }
  const noRelease = (x: ShipRow) => tick(x, { no_release: true }, `${x.identifier} needs no release`)
  const releasedCell = (x: ShipRow) => {
    if (x.next && x.more_since) return <span className="rel-next" title={`Live in ${x.more_since} already; more of it was merged on ${pending?.branch || 'development'} since and goes out with the next push`}><Icon name="git-branch" size={12} /><span className="ellipsis">Next push · rest live in {x.more_since}</span></span>
    if (x.release_id) return <span className="rel-ok" title={x.released_from ? 'All its sub-issues are live' : undefined}><Icon name="check" size={12} /><span className="ellipsis">{x.version} · {relDay(x.released_at)}</span><span className="rel-auto">auto</span></span>
    if (x.next) return <span className="rel-next" title={`Merged on ${pending?.branch || 'development'}: goes out with the next push`}><Icon name="git-branch" size={12} />Next push</span>
    const lost = !pending ? 'Next push' : x.prs ? 'Not found on the way' : 'No PR linked'
    const why = x.prs ? `Its pull request is not among those merged on ${pending?.branch || 'development'} since ${pending?.base || 'the last release'}` : 'No pull request is linked to it, so no release can carry it'
    return <span className="rel-lost" onClick={e => e.stopPropagation()}>
      <span className={pending ? 'rel-wait' : 'muted'} title={pending ? why : undefined}>{x.sub_total && x.sub_released ? `${x.sub_released}/${x.sub_total} live` : lost}</span>
      {v.can_test && pending && <MenuButton label={`What to do with ${x.identifier}`} className="btn ghost icon-only sm rel-more" width={220} items={[
        { label: 'Link its pull request…', icon: 'git-pr', onSelect: () => setLinkPR(x) },
        { label: 'No release needed', icon: 'check-circle', onSelect: () => noRelease(x) },
      ]}><Icon name="more" size={14} /></MenuButton>}
    </span>
  }
  const toldCell = (x: ShipRow) => {
    if (x.told_at) return <span className="rel-ok" title={x.told_by ? `Told by ${personName(app.person(x.told_by))}` : 'Told before tracking started'}><Icon name="check" size={12} />{relDay(x.told_at)}</span>
    const ok = testsDone(x) && !!x.release_id
    if (!ok) return <span className="faint">—</span>
    return <input type="checkbox" checked={false} disabled={!v.can_tell || busy === x.id} aria-label={`Users told about ${x.identifier}`}
      title={!v.can_tell ? 'Only the team’s announcers tick this' : x.flag_state?.prod === 'off' ? `Its flag ${x.flag} is off in production: users can’t see it yet` : 'Tick once users know'}
      onClick={e => e.stopPropagation()} onChange={() => tick(x, { told: true }, `${x.identifier} marked as told`)} />
  }
  const cols: { label: string; width: string; cell: (x: ShipRow) => React.ReactNode; cls?: string }[] = [
    { label: userTesting ? 'Engineer tested' : 'Tested', width: 'minmax(118px, 1fr)', cell: testedCell },
    ...(userTesting ? [{ label: 'User tested', width: 'minmax(132px, 1fr)', cell: userCell }] : []),
    ...(flagsOn ? [{ label: 'Feature flag', width: 'minmax(130px, 1.1fr)', cell: flagCell }] : []),
    { label: 'Released to prod', width: 'minmax(130px, 1.1fr)', cell: releasedCell },
    { label: 'Users told', width: '84px', cell: toldCell, cls: 'rel-told' },
  ]
  const grid = `76px minmax(170px, 2.2fr) minmax(100px, 1fr) 44px ${cols.map(c => c.width).join(' ')}`
  const rowOf = (x: ShipRow) => {
    const who = requestedLabel(x)
    const p = app.person(x.assignee_id)
    const notTested = shown === 'next' && !testsDone(x)
    return (
      <div key={x.id} className={`rel-tr ${notTested ? 'rel-untested' : ''}`} role="row" data-pocket-ask onClick={() => navigate(`/issue/${x.identifier}`)}>
        <span className="rel-id">{x.identifier}</span>
        <span className="rel-title"><span className="ellipsis-2">{x.title}</span>
          {(x.project_name || x.epic_title || (x.next && x.state_type !== 'completed')) && <span className="rel-where xsmall">
            {x.next && x.state_type !== 'completed' && <span className="rel-state" title="Merged, though the issue isn't Done yet">{x.state_name || 'Not done'}</span>}
            {x.project_name && group !== 'project' && <span className="rel-chip" title="Project"><Icon name="target" size={11} /><span className="ellipsis">{x.project_name}</span></span>}
            {x.epic_title && group !== 'epic' && <span className="rel-chip epic" title={`Epic ${x.epic_identifier}`}><Icon name="epic" size={11} /><span className="ellipsis">{x.epic_title}</span></span>}
          </span>}</span>
        <span className="rel-req">
          <button type="button" className={`rel-val ${who ? '' : 'is-empty'}`} disabled={!v.can_test} onClick={e => { e.stopPropagation(); setEdit({ row: x, at: rectOf(e.currentTarget) }) }}>
            {x.requested && <span className={`rel-kind ${x.requested}`}>{x.requested === 'client' ? 'Client' : 'Internal'}</span>}
            <span className="ellipsis-2">{x.requested === 'client' ? [x.client_name, x.requested_user].filter(Boolean).join(' ') : x.requested === 'internal' ? x.requested_user : 'Set…'}</span>
          </button>
        </span>
        <span className="rel-owner">{p ? <PersonAvatar person={p} size={22} title={personName(p)} /> : <span className="faint">—</span>}</span>
        {cols.map(c => <span key={c.label} data-label={c.label} className={c.cls}>{c.cell(x)}</span>)}
      </div>
    )
  }
  const groups = (list: ShipRow[]): { key: string; label: React.ReactNode; rows: ShipRow[] }[] => {
    if (group === 'none') return [{ key: 'all', label: null, rows: list }]
    const m = new Map<string, { key: string; label: React.ReactNode; rows: ShipRow[]; sort: string }>()
    for (const x of list) {
      const key = group === 'project' ? String(x.project_id || 0) : String(x.epic_id || 0)
      const name = group === 'project' ? (x.project_name || '') : (x.epic_title || '')
      if (!m.has(key)) m.set(key, { key, sort: name ? name.toLowerCase() : '￿',
        label: name ? <><Icon name={group === 'project' ? 'target' : 'epic'} size={13} />{group === 'epic' && <span className="rel-id">{x.epic_identifier}</span>}{name}</> : <span className="muted">{group === 'project' ? 'No project' : 'No epic'}</span>, rows: [] })
      m.get(key)!.rows.push(x)
    }
    return [...m.values()].sort((a, b) => a.sort.localeCompare(b.sort))
  }
  const table = (list: ShipRow[]) => (
    <div className="rel-table" role="table" style={{ ['--rel-cols' as string]: grid }}>
      <div className="rel-tr rel-th" role="row">
        <span>ID</span><span>Issue</span><span>Requested by</span><span>Owner</span>{cols.map(c => <span key={c.label}>{c.label}</span>)}
      </div>
      {groups(list).map(g => <div key={g.key} role="rowgroup">
        {g.label && <div className="rel-group" role="row">{g.label}<span className="muted">{g.rows.length}</span></div>}
        {g.rows.map(rowOf)}
      </div>)}
    </div>
  )
  const people = app.people.filter(pp => team.members?.some(m => m.id === pp.id))
  const empty: Record<View, string> = {
    ready: 'Nothing to announce: everything tested and live has been told.',
    flag: 'Nothing tested and live waits behind a flag that is off.',
    test: 'Nothing waits for a user test.',
    next: pending ? (pending.error || `No issue is merged on ${pending.branch} since ${pending.base}.`) : '',
    waiting: 'Nothing waits.',
    told: 'Nothing told yet.',
  }
  const sub: Record<View, React.ReactNode> = {
    ready: <>Tested{userTesting ? ' by the engineer and users' : ''}, live{flagsOn ? ', flag on' : ''}; users not told yet</>,
    flag: <>Tested and live, but its feature flag is off in production: users can’t see it yet. Turn the flags on in a planned release.</>,
    test: <>Tested by the engineer; a user tester’s turn ({v.settings.test_days || 7} days), the longest waiting first</>,
    next: pending ? <>Merged on {pending.branch} since {pending.base}, goes live with the next push{v.next_untested ? <> · <b className="rel-wait">{v.next_untested} not tested</b> (highlighted)</> : null}</> : null,
    waiting: <>Live but not tested, or done but not on its way to production</>,
    told: <>Users were told</>,
  }
  const card = (k: View, label: string, n: number, note: React.ReactNode, cls = '') => (
    <button type="button" className={`rel-card ${shown === k ? 'on' : ''} ${cls}`} onClick={() => setView(k)} aria-pressed={shown === k}>
      <div className="rel-card-lbl">{label}</div><div className="rel-card-num">{n}</div><div className="muted xsmall">{note}</div>
    </button>
  )

  return (
    <div className="rel-page scroll-area">
      {setupMissing && v.can_admin && <div className="callout"><Icon name="info" size={15} /><span>
        {!v.settings.repo ? 'Choose the repository whose releases go to production' : 'Choose the Slack channel for release messages'} in <Link to={`/team/${team.key}/settings/releases`}>Team settings → Releases</Link>.
      </span></div>}
      {nextTesting.length > 0 && <div className="callout warn rel-testing"><Icon name="alert-triangle" size={15} /><span>
        <b>User testing running – check before pushing.</b> {nextTesting.length} issue{nextTesting.length === 1 ? '' : 's'} in the next push wait{nextTesting.length === 1 ? 's' : ''} for a user test{testingEpics.length ? <> ({testingEpics.join(', ')})</> : null}: a push now takes {nextTesting.length === 1 ? 'it' : 'them'} to production untested.
        {' '}<button type="button" className="link-btn" onClick={() => setView('test')}>See what is being tested</button>
      </span></div>}
      <div className="rel-cards">
        {card('ready', 'Ready to announce', v.ready.length, userTesting || flagsOn ? 'Both tests, live, users can see it' : 'Tested + live, users not told yet', 'ready')}
        {flagsOn && card('flag', 'Behind a flag', (v.flag_off || []).length, 'Tested + live, flag off in prod', 'flag')}
        {userTesting && card('test', 'To test', (v.to_test || []).length, soon ? <span className="rel-wait">{soon} by tomorrow</span> : 'Waiting for a user test', 'test')}
        {pending && card('next', 'Next release', (v.next || []).length, pending.error ? <span className="danger-text">{pending.error}</span> : v.next_untested ? <span className="rel-wait">{v.next_untested} not tested</span> : `On ${pending.branch}, not live yet`, 'next')}
        {card('waiting', 'Done, not ready', v.waiting.length, 'Not tested or not on its way', 'waiting')}
        {card('told', 'Already told', v.told.length, lastTold ? `Last ${relDay(lastTold)}` : 'Nothing told yet', 'told')}
        <div className="rel-card rel-card-info"><div className="rel-card-lbl">Last push to production</div><div className="rel-card-num">{last ? last.version : '—'}</div>
          <div className="muted xsmall">{last ? <>{relDateTime(last.published_at)}{last.slack_posted_at && v.slack_channel ? <> · posted in {v.slack_channel}</> : last.slack_error ? <span className="danger-text"> · Slack: {last.slack_error}</span> : null}</> : 'No release seen yet'}</div></div>
      </div>

      <div className="rel-filters">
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
        <Select size="sm" className="inline" value={when} onChange={setWhen} label="Date"
          options={[{ value: 'all', label: 'Any date' }, ...(lastTold ? [{ value: 'told' as When, label: `Since users were last told: ${relDay(lastTold)}` }] : []), { value: '7', label: 'Last 7 days' }, { value: '30', label: 'Last 30 days' }]} />
        {filtered && <button type="button" className="btn ghost sm" onClick={() => { setClient(0); setReq('all'); setOwner(0); setProject(0); setEpic(0); setWhen('all'); setQ('') }}>Clear</button>}
        <span className="spacer" />
        <Select size="sm" className="inline" value={group} onChange={setGroup} label="Group"
          options={[{ value: 'none', label: 'No grouping' }, { value: 'project', label: 'Group by project' }, { value: 'epic', label: 'Group by epic' }]} />
        <input className="rel-search" value={q} onChange={e => setQ(e.target.value)} placeholder="Search by ID, title, user or flag…" aria-label="Search" />
      </div>

      <div className="muted small rel-view-sub">{sub[shown]}<span className="muted"> · {rows.length}{filtered ? ` of ${lists[shown].length}` : ''}</span></div>
      {rows.length ? table(rows) : <div className="rel-empty muted small">{filtered ? 'Nothing matches the filters.' : empty[shown]}</div>}

      {shown === 'next' && pending && pending.unlinked.length > 0 && <>
        <button type="button" className="rel-sub-toggle" onClick={() => setShowUnlinked(o => !o)} aria-expanded={showUnlinked}>
          <Icon name={showUnlinked ? 'chevron-down' : 'chevron-right'} size={12} />{pending.unlinked.length} merged pull request{pending.unlinked.length === 1 ? '' : 's'} without an issue
          <span className="muted"> · link the ones users should hear about, ignore the rest</span></button>
        {showUnlinked && <UnlinkedPRs team={team} repo={pending.repo} prs={pending.unlinked} canEdit={v.can_test} onChanged={load} />}
      </>}

      {v.flags && <FlagsPanel team={team} flags={v.flags} byId={byId} canRead={v.can_test} onRead={load} />}

      <h3 className="rel-h">Release history<span className="spacer" />
        {v.can_test && v.settings.repo && <button type="button" className="btn ghost sm rel-btn" disabled={busy === -1} onClick={check} title={`Ask GitHub for new releases of ${v.settings.repo} now (it is also asked every few minutes)`}>{busy === -1 ? <Spinner size={11} /> : <Icon name="refresh" size={12} />}Check GitHub now</button>}
      </h3>
      {!v.releases.length ? <Empty title="No releases yet" icon="package">The next release published on GitHub for {v.settings.repo || 'the production repository'} shows up here with the issues it carried.{v.can_admin && <> Past releases can be read in <Link to={`/team/${team.key}/settings/releases`}>Team settings → Releases</Link>.</>}</Empty> : (
        <div className="rel-table rel-hist" role="table">
          <div className="rel-tr rel-th" role="row"><span>Version</span><span>Pushed to production</span><span>Issues</span><span>Users told</span><span /></div>
          {v.releases.map(r => {
            const n = r.issue_ids.length
            const allTold = n > 0 && r.told === n
            const readyIn = r.issue_ids.filter(id => { const x = byId.get(id); return x && !x.told_at && testsDone(x) }).length
            return (
              <div key={r.id} className={`rel-hist-item ${open === r.id ? 'open' : ''}`}>
                <div className="rel-tr" role="row" onClick={() => setOpen(o => o === r.id ? 0 : r.id)}>
                  <span className="rel-ver"><Icon name={open === r.id ? 'chevron-down' : 'chevron-right'} size={12} />{r.url ? <a href={r.url} target="_blank" rel="noreferrer" onClick={e => e.stopPropagation()}>{r.version}</a> : r.version}</span>
                  <span>{relDateTime(r.published_at)}{r.imported && <span className="faint xsmall"> · read later</span>}</span>
                  <span>{n} issue{n === 1 ? '' : 's'}{r.unlinked > 0 && <span className="rel-wait xsmall" title="Merged pull requests that belong to no issue"> · {r.unlinked} PR{r.unlinked === 1 ? '' : 's'} without an issue</span>}{r.parts > 0 && <span className="muted xsmall"> + {r.parts} sub-issue{r.parts === 1 ? '' : 's'}</span>}{r.note && !n && <span className="muted xsmall" title={r.note}> · {r.note}</span>}</span>
                  <span>{!n ? <span className="faint">—</span> : allTold ? <span className="rel-ok"><Icon name="check" size={12} />All{r.told_at ? ` · ${relDay(r.told_at)}` : ''}</span> : <span className="rel-wait">{r.told} of {n}</span>}</span>
                  <span className="rel-hist-act" onClick={e => e.stopPropagation()}>
                    {v.can_tell && readyIn > 0 && <button type="button" className="btn sm rel-btn" disabled={busy === -r.id} onClick={() => tellAll(r)}>{busy === -r.id ? <Spinner size={11} /> : <Icon name="check" size={12} />}Mark {readyIn} told</button>}
                    {v.can_admin && v.settings.slack_channel_id && <button type="button" className="btn ghost sm rel-btn" disabled={busy === -r.id} onClick={() => repost(r)} title={`Post this release in ${v.slack_channel}`}><Icon name="message" size={12} />{r.slack_posted_at ? 'Post again' : 'Post to Slack'}</button>}
                  </span>
                </div>
                {open === r.id && <div className="rel-hist-list">
                  {!n && <div className="muted small">{r.note || 'No issues of this team in it.'}</div>}
                  {r.unlinked > 0 && <ReleaseUnlinked team={team} release={r} canEdit={v.can_test} onChanged={load} />}
                  {r.issue_ids.map(id => { const x = byId.get(id); return x ? <Link key={id} to={`/issue/${x.identifier}`} className="rel-hist-row">
                    <span className="rel-id">{x.identifier}</span><span className="ellipsis grow">{x.title}</span>
                    <span className="muted xsmall">{requestedLabel(x)}</span>
                    {x.told_at ? <span className="rel-ok xsmall"><Icon name="check" size={11} />told</span> : x.flag_state?.prod === 'off' && testsDone(x) ? <span className="rel-wait xsmall">flag off</span> : testsDone(x) ? <span className="rel-ready xsmall">ready</span> : <span className="rel-wait xsmall">{x.tested_at ? 'user test' : 'not tested'}</span>}
                  </Link> : null })}
                </div>}
              </div>
            )
          })}
        </div>
      )}

      {linkPR && <Prompt title={`Link the pull request of ${linkPR.identifier}`} placeholder={`Its number (e.g. 7418) or address`} button="Link" onClose={() => setLinkPR(null)}
        onDone={async val => {
          const x = linkPR; setLinkPR(null)
          const t = val.trim(), num = t.replace(/^#/, '')
          const url = /^\d+$/.test(num) ? `https://github.com/${v.settings.repo}/pull/${num}` : t
          try { await api.post(`${V1}/issues/${x.id}/pull-requests`, { url }); toast(`Linked to ${x.identifier}: the release that carries it marks it live`); load() } catch (e) { toast(errMsg(e), 'err') }
        }} />}
      {edit && <RequestedPopover anchor={edit.at} teamKey={team.key} ship={edit.row} clients={v.clients} onClose={() => setEdit(null)}
        onSave={async body => { const x = edit.row; setEdit(null); try { await putIssueRelease(x.id, body); load() } catch (e) { toast(errMsg(e), 'err') } }} />}
      {flagEdit && <FlagPopover anchor={flagEdit.at} ship={flagEdit.row} flags={(v.flags?.list || []).map(f => f.name)} onClose={() => setFlagEdit(null)}
        onSave={async body => { const x = flagEdit.row; setFlagEdit(null); try { await putIssueRelease(x.id, body); toast(body.flag_mode === 'set' ? `${x.identifier} sits behind ${body.flag}` : body.flag_mode === 'none' ? `${x.identifier}: no flag` : `${x.identifier}: flag found by itself`); load() } catch (e) { toast(errMsg(e), 'err') } }} />}
    </div>
  )
}

/** The feature flags: each one's value per environment, those on in
 *  development but not in production first, and the issues behind each. */
function FlagsPanel({ team, flags, byId, canRead, onRead }: { team: Team; flags: FlagsView; byId: Map<number, ShipRow>; canRead: boolean; onRead: () => void }) {
  const { toast } = useToast()
  const [open, setOpen] = useState(() => localStorage.getItem('rel-flags-open') !== '0')
  const [which, setWhich] = useState<'behind' | 'issues' | 'all'>('behind')
  const [q, setQ] = useState('')
  const [reading, setReading] = useState(false)
  useEffect(() => { localStorage.setItem('rel-flags-open', open ? '1' : '0') }, [open])
  const behind = flags.list.filter(f => f.dev === 'on' && f.prod !== 'on')
  const withIssues = flags.list.filter(f => f.issues.length > 0)
  const base = which === 'behind' ? behind : which === 'issues' ? withIssues : flags.list
  const s = q.trim().toUpperCase()
  const list = (s ? base.filter(f => f.name.includes(s)) : base).slice().sort((a, b) => which === 'behind' ? (a.behind_since || '').localeCompare(b.behind_since || '') : a.name.localeCompare(b.name))
  const errors = flags.envs.filter(e => e.error)
  const lastRead = flags.envs.map(e => e.read_at).filter(Boolean).sort()[0]
  const read = async () => {
    setReading(true)
    try { const r = await api.post<{ flags: number }>(`${V1}/teams/${team.key}/releases/flags/read`, {}); toast(`Read ${r.flags} flags`); onRead() }
    catch (e) { toast(errMsg(e), 'err') } finally { setReading(false) }
  }
  const val = (v: string | undefined) => <span className={`rel-flag-st ${v || 'unset'}`}>{v === 'on' ? 'On' : v === 'off' ? 'Off' : '—'}</span>
  return <>
    <h3 className="rel-h"><button type="button" className="rel-told-toggle rel-h" onClick={() => setOpen(o => !o)} aria-expanded={open}>
      <Icon name={open ? 'chevron-down' : 'chevron-right'} size={13} /><Icon name="flag" size={13} />Feature flags<span className="muted">{flags.list.length}</span></button>
      {behind.length > 0 && <span className="rel-wait small">{behind.length} on in development, not in production</span>}
      <span className="spacer" />
      {canRead && <button type="button" className="btn ghost sm rel-btn" disabled={reading} onClick={read} title={lastRead ? `Last read ${relDateTime(lastRead)}; read again every 30 minutes and after each release` : undefined}>{reading ? <Spinner size={11} /> : <Icon name="refresh" size={12} />}Read flags now</button>}
    </h3>
    {open && <>
      {errors.length > 0 && <div className="callout danger"><Icon name="alert" size={15} /><span>{errors.map(e => `${e.name}: ${e.error}`).join(' · ')}</span></div>}
      <div className="rel-filters">
        <Segmented size="sm" value={which} onChange={setWhich} label="Which flags" options={[
          { value: 'behind', label: `On in dev, not in prod · ${behind.length}` }, { value: 'issues', label: `With issues · ${withIssues.length}` }, { value: 'all', label: `All · ${flags.list.length}` }]} />
        <span className="spacer" />
        <input className="rel-search" value={q} onChange={e => setQ(e.target.value)} placeholder="Find a flag…" aria-label="Find a flag" />
      </div>
      {!flags.list.length ? <div className="rel-empty muted small">{lastRead ? 'No flags found in the env files.' : 'The flags are read in a moment (or press Read flags now).'}</div>
        : !list.length ? <div className="rel-empty muted small">{which === 'behind' ? 'Every flag on in development is on in production too.' : 'No flag matches.'}</div> : (
        <div className="rel-table rel-flags" role="table" style={{ ['--rel-flag-cols' as string]: `minmax(200px, 2fr) ${flags.envs.map(() => 'minmax(84px, 0.7fr)').join(' ')} minmax(130px, 1fr) minmax(140px, 1.4fr)` }}>
          <div className="rel-tr rel-th" role="row"><span>Flag</span>{flags.envs.map(e => <span key={e.name} title={`${e.files.join(' + ')} at ${e.read_ref || e.ref || '…'}`}>{e.name}{e.prod && <span className="faint"> · prod</span>}</span>)}<span>Off in prod for</span><span>Issues</span></div>
          {list.map(f => {
            const d = f.dev === 'on' && f.prod !== 'on' && f.behind_since ? daysSince(f.behind_since) : -1
            return <div key={f.name} className={`rel-tr ${d >= 0 ? 'rel-flag-behind' : ''}`} role="row">
              <span className="rel-flag-name ellipsis" title={f.name}>{f.name}</span>
              {flags.envs.map(e => <span key={e.name} data-label={e.name} title={f.changed[e.name] ? `Since ${relDay(f.changed[e.name])}` : undefined}>{val(f.envs[e.name])}</span>)}
              <span data-label="Off in prod for">{d >= 0 ? <span className={d >= 14 ? 'rel-wait' : ''} title={`On in development since ${relDay(f.behind_since)}`}>{d} day{d === 1 ? '' : 's'}</span> : <span className="faint">—</span>}</span>
              <span data-label="Issues" className="rel-flag-issues">{f.issues.length ? f.issues.slice(0, 6).map(id => { const x = byId.get(id); return x ? <Link key={id} to={`/issue/${x.identifier}`} title={x.title}>{x.identifier}</Link> : null }) : <span className="faint">—</span>}{f.issues.length > 6 && <span className="muted"> +{f.issues.length - 6}</span>}</span>
            </div>
          })}
        </div>
      )}
    </>}
  </>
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
