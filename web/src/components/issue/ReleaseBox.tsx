// An issue's way out (teams that track releases): who asked for it, Tested,
// Released to production (set by the release itself) and Users told.
import { useCallback, useEffect, useState } from 'react'
import { useApp, useLive } from '../../lib/app-context'
import type { IssueDetail } from '../../lib/types'
import { addClient, flagFromWords, flagWord, getIssueRelease, putIssueRelease, relDay, requestedLabel, type IssueRelease, type Requested, type ShipRow, type TeamClient } from '../../lib/releases'
import { Icon } from '../icons'
import { personName } from '../issue-bits'
import { Select } from '../Select'
import { errMsg, Popover, rectOf, Segmented, useToast, type Anchor } from '../ui'

export function ReleaseBox({ issue, canEdit }: { issue: IssueDetail; canEdit: boolean }) {
  const app = useApp()
  const { toast } = useToast()
  const [data, setData] = useState<IssueRelease | null>(null)
  const [edit, setEdit] = useState<Anchor | null>(null)
  const [flagAt, setFlagAt] = useState<Anchor | null>(null)
  const [busy, setBusy] = useState(false)
  const load = useCallback(() => { getIssueRelease(issue.id).then(setData).catch(() => setData(null)) }, [issue.id])
  useEffect(() => { load() }, [load, issue.updated_at])
  useLive(load, ['issue', 'team'], [issue.team_id])
  if (!data?.enabled) return null
  const x = data.ship
  const put = async (body: Parameters<typeof putIssueRelease>[1], ok?: string) => {
    setBusy(true)
    try { setData(await putIssueRelease(issue.id, body)); if (ok) toast(ok) } catch (e) { toast(errMsg(e), 'err') } finally { setBusy(false) }
  }
  const tested = !!x.tested_at, released = !!x.release_id, told = !!x.told_at
  const userTesting = !!data.user_testing && !x.no_user_test, userTested = !!x.user_tested_at
  const testsDone = tested && (!userTesting || userTested)
  const tester = app.person(x.tested_by)
  const handed = !!x.handed_over_at
  const hander = app.person(x.handed_over_by || null)
  const isEpic = !!issue.is_epic
  const userTester = app.person(x.user_tested_by || null)
  const teller = app.person(x.told_by)
  const tellWhy = !data.can_tell ? 'Only the team’s announcers tick this (Team settings → Releases)'
    : !testsDone || !released ? `Possible once it is tested${userTesting ? ' by the engineer and a user tester' : ''} and live on production` : ''
  const t = data.test
  const fs = x.flag_state
  const who = requestedLabel(x)
  const flagLine = data.flags_on && <div className={`rel-line ${fs?.prod === 'on' ? 'on' : ''}`}>
    <Icon name="flag" size={13} className="rel-ico" />
    <span className="lbl">Feature flag</span>
    <button type="button" className={`rel-val ${x.flag ? '' : 'is-empty'}`} disabled={!data.can_test} onClick={e => setFlagAt(rectOf(e.currentTarget))}
      title={x.flag ? `${flagFromWords(x.flag_from)}${fs ? ` · ${Object.entries(fs.envs).map(([e, v]) => `${e}: ${v}`).join(' · ')}` : ''}` : x.flag_from === 'none' ? 'Set by hand: no flag' : isEpic ? 'Its issues take this flag unless they have their own' : 'None found in its pull requests'}>
      {x.flag ? <><span className={`rel-flag-dot ${fs?.prod || 'unset'}`} /><span className="ellipsis rel-flag-name">{x.flag}</span><span className={`rel-flag-st ${fs?.prod || 'unset'}`} title="In production">{flagWord(fs?.prod)}</span></>
        : <span className="ellipsis">{x.flag_from === 'none' ? 'No flag' : isEpic ? 'Set one for its issues' : 'None found'}</span>}
    </button>
  </div>
  const flagPop = flagAt && <FlagPopover anchor={flagAt} ship={x} flags={data.flags || []} onClose={() => setFlagAt(null)}
    onSave={async body => { setFlagAt(null); await put(body, body.flag_mode === 'set' ? `Behind ${body.flag}` : body.flag_mode === 'none' ? 'No flag' : 'Flag found by itself') }} />
  if (isEpic) { // an epic: the flag its issues take and its hand-over to the user testers
    if (!data.flags_on && !userTesting) return null
    return (
      <div className="ip-side-sec rel-box">
        <h4><Icon name="package" size={13} />Release</h4>
        {userTesting && <label className={`rel-line rel-check ${handed ? 'on' : ''}`}
          title="Every issue of this epic goes to the user testers’ To test list, tested by an engineer or not; the Releases page warns “User testing running – check before pushing” until they are tested">
          <input type="checkbox" checked={handed} disabled={busy || !data.can_test}
            onChange={e => put({ handed_over: e.target.checked }, e.target.checked ? 'The epic is in user testing' : 'The epic is out of user testing')} />
          <span className="lbl">In user testing</span>
          <span className="rel-note">{handed ? <>{personName(hander)} · {relDay(x.handed_over_at)}</> : 'Hand it over to the user testers'}</span>
        </label>}
        {flagLine}
        {flagPop}
      </div>
    )
  }
  return (
    <div className="ip-side-sec rel-box">
      <h4><Icon name="package" size={13} />Release</h4>
      <div className="rel-line">
        <Icon name="users" size={13} className="rel-ico" />
        <span className="lbl">Requested by</span>
        <button type="button" className={`rel-val ${who ? '' : 'is-empty'}`} disabled={!canEdit} onClick={e => setEdit(rectOf(e.currentTarget))}>
          {x.requested && <span className={`rel-kind ${x.requested}`}>{x.requested === 'client' ? 'Client' : 'Internal'}</span>}
          <span className="ellipsis">{x.requested === 'client' ? [x.client_name, x.requested_user].filter(Boolean).join(' · ') : x.requested === 'internal' ? x.requested_user : 'Not set'}</span>
        </button>
      </div>
      <label className={`rel-line rel-check ${tested ? 'on' : ''}`} title={x.tested_from ? 'All its sub-issues are tested' : undefined}>
        <input type="checkbox" checked={tested} disabled={busy || !data.can_test || !!x.tested_from || (told && tested)}
          onChange={e => put({ tested: e.target.checked }, e.target.checked ? 'Marked as tested' : undefined)} />
        <span className="lbl">{userTesting ? 'Engineer tested' : 'Tested'}</span>
        <span className="rel-note">{tested ? <>{x.tested_from ? 'all sub-issues' : x.tested_ci ? 'its checks passed' : personName(tester)} · {relDay(x.tested_at)}</>
          : x.sub_total ? `${x.sub_tested} of ${x.sub_total} sub-issues` : 'Not yet'}</span>
      </label>
      {userTesting && data.can_test && !userTested && (!tested || handed) && <label className={`rel-line rel-check ${handed ? 'on' : ''}`}
        title={x.handed_from === 'epic' ? 'Its epic is handed over to the user testers' : 'Goes to the user testers’ To test list now, before the engineer’s test'}>
        <input type="checkbox" checked={handed} disabled={busy || x.handed_from === 'epic'}
          onChange={e => put({ handed_over: e.target.checked }, e.target.checked ? 'Handed over to the user testers' : undefined)} />
        <span className="lbl">Handed over</span>
        <span className="rel-note">{handed ? <>{x.handed_from === 'epic' ? 'with its epic' : personName(hander)} · {relDay(x.handed_over_at)}</> : 'To the user testers'}</span>
      </label>}
      {userTesting && <label className={`rel-line rel-check ${userTested ? 'on' : ''}`}
        title={!data.can_user_test ? 'Only the team’s user testers tick this (Team settings → Releases)' : x.user_tested_from ? 'All its sub-issues are tested by users' : undefined}>
        <input type="checkbox" checked={userTested} disabled={busy || !data.can_user_test || !!x.user_tested_from || (told && userTested)}
          onChange={e => put({ user_tested: e.target.checked }, e.target.checked ? 'Marked as tested by users' : undefined)} />
        <span className="lbl">User tested</span>
        <span className="rel-note">{userTested ? <>{x.user_tested_from ? 'all sub-issues' : personName(userTester)} · {relDay(x.user_tested_at)}</>
          : t?.not_started ? <span className="rel-day" title={`Handed over early: the ${t.days} test days start when an engineer marks it tested`}>Days start at engineer test</span>
          : t ? <span className={`rel-day ${t.late ? 'late' : t.soon ? 'soon' : ''}`} title={`Users test it by ${relDay(t.due_by)}`}>{t.late ? `Late since ${relDay(t.due_by)}` : `Day ${t.day} of ${t.days}`}</span>
          : x.sub_total ? `${x.sub_user_tested || 0} of ${x.sub_total} sub-issues` : tested || handed ? 'Not yet' : 'After the engineer’s test or a hand-over'}</span>
      </label>}
      {flagLine}
      <div className={`rel-line ${released ? 'on' : ''}`}>
        <Icon name={released ? 'check' : 'clock'} size={13} className="rel-ico" />
        <span className="lbl">Live on prod</span>
        <span className="rel-note">{released ? <>{data.release_url ? <a href={data.release_url} target="_blank" rel="noreferrer">{x.version}</a> : x.version} · {relDay(x.released_at)}{x.next && x.more_since && <>, more in the next push</>}</>
          : x.no_release ? 'Not needed' : x.sub_total ? `${x.sub_released} of ${x.sub_total} sub-issues` : x.next ? 'On its way, next push' : 'With the next push'}</span>
      </div>
      {!released && <label className={`rel-line rel-check ${x.no_release ? 'on' : ''}`}
        title={x.no_release_why === 'label' ? 'One of its labels is set to need no release (Team settings → Releases)' : 'Work users don’t get through a release: config, docs, a meeting…'}>
        <input type="checkbox" checked={!!x.no_release} disabled={busy || !data.can_test || x.no_release_why === 'label'}
          onChange={e => put({ no_release: e.target.checked }, e.target.checked ? 'Needs no release: left out of the Releases lists' : undefined)} />
        <span className="lbl">No release needed</span>
        <span className="rel-note">{x.no_release_why === 'label' ? 'by its label' : ''}</span>
      </label>}
      <label className={`rel-line rel-check ${told ? 'on' : ''}`} title={told ? undefined : tellWhy}>
        <input type="checkbox" checked={told} disabled={busy || !data.can_tell || (!told && (!testsDone || !released))}
          onChange={e => put({ told: e.target.checked }, e.target.checked ? 'Marked as told to users' : undefined)} />
        <span className="lbl">Users told</span>
        <span className="rel-note">{told ? <>{x.told_by ? personName(teller) : 'before tracking'} · {relDay(x.told_at)}</> : testsDone && released ? (fs?.prod === 'off' ? 'Flag off in production' : 'Ready to announce') : '—'}</span>
      </label>
      {edit && <RequestedPopover anchor={edit} teamKey={app.team(issue.team_id)?.key || String(issue.team_id)} ship={x} clients={data.clients}
        onClose={() => setEdit(null)} onSave={async body => { setEdit(null); await put(body) }} />}
      {flagPop}
    </div>
  )
}

/** Which feature flag an issue sits behind: found by itself (from its pull
 *  requests, its issue or its epic), one picked by hand, or none. */
export function FlagPopover({ anchor, ship, flags, onClose, onSave }: {
  anchor: Anchor; ship: Pick<ShipRow, 'flag_mode' | 'flag' | 'flag_found' | 'flag_from'>; flags: string[]
  onClose: () => void; onSave: (body: { flag_mode: '' | 'set' | 'none'; flag?: string }) => void
}) {
  const [mode, setMode] = useState<'' | 'set' | 'none'>(ship.flag_mode || '')
  const [flag, setFlag] = useState(ship.flag_mode === 'set' ? (ship.flag || '') : (ship.flag || ship.flag_found || ''))
  const options = [...new Set([...(flag ? [flag] : []), ...flags])].sort().map(f => ({ value: f, label: f }))
  const auto = ship.flag_mode === '' && ship.flag ? `${ship.flag} (${flagFromWords(ship.flag_from)})` : ship.flag_found ? `${ship.flag_found} (found in its pull request)` : 'none found yet'
  return (
    <Popover anchor={anchor} onClose={onClose} width={340} label="Feature flag" prefer="below">
      <form className="stack rel-pop" onSubmit={e => { e.preventDefault(); onSave(mode === 'set' ? { flag_mode: 'set', flag } : { flag_mode: mode }) }}>
        <div className="rel-pop-title">Feature flag</div>
        <Segmented size="sm" value={mode} onChange={setMode} label="Feature flag" options={[
          { value: '', label: 'Find it' }, { value: 'set', label: 'Choose' }, { value: 'none', label: 'No flag' }]} />
        {mode === '' && <div className="muted xsmall">From its pull requests (the flag their lines add or use), else its issue’s or its epic’s: {auto}.</div>}
        {mode === 'set' && <Select value={flag} onChange={setFlag} label="Flag" placeholder="Choose the flag…" searchable options={options} />}
        {mode === 'none' && <div className="muted xsmall">Users see it as soon as it is live.</div>}
        <div className="row"><span className="spacer" /><button type="button" className="btn sm" onClick={onClose}>Cancel</button><button type="submit" className="btn primary sm" disabled={mode === 'set' && !flag}>Save</button></div>
      </form>
    </Popover>
  )
}

/** Edit who asked for an issue: not set / internal / a client (+ which user there). */
export function RequestedPopover({ anchor, teamKey, ship, clients, onClose, onSave }: {
  anchor: Anchor; teamKey: string; ship: Pick<ShipRow, 'requested' | 'client_id' | 'requested_user'>; clients: TeamClient[]
  onClose: () => void; onSave: (body: { requested: Requested; client_id: number; requested_user: string }) => void
}) {
  const { toast } = useToast()
  const [kind, setKind] = useState<Requested>(ship.requested)
  const [client, setClient] = useState<number>(ship.client_id || 0)
  const [user, setUser] = useState(ship.requested_user)
  const [list, setList] = useState(clients)
  const [adding, setAdding] = useState(!clients.length)
  const [name, setName] = useState('')
  const add = async () => {
    if (!name.trim()) return
    try { const c = await addClient(teamKey, name); setList(l => l.some(x => x.id === c.id) ? l : [...l, c].sort((a, b) => a.name.localeCompare(b.name))); setClient(c.id); setName(''); setAdding(false) }
    catch (e) { toast(errMsg(e), 'err') }
  }
  const save = () => {
    if (kind === 'client' && !client) { toast('Choose the client, or add one', 'err'); return }
    onSave({ requested: kind, client_id: kind === 'client' ? client : 0, requested_user: kind ? user.trim() : '' })
  }
  return (
    <Popover anchor={anchor} onClose={onClose} width={320} label="Requested by" prefer="below">
      <form className="stack rel-pop" onSubmit={e => { e.preventDefault(); save() }}>
        <div className="rel-pop-title">Requested by</div>
        <Segmented size="sm" value={kind} onChange={setKind} label="Requested by" options={[
          { value: 'client', label: 'Client' }, { value: 'internal', label: 'Internal' }, { value: '', label: 'Not set' }]} />
        {kind === 'internal' && <div className="muted xsmall">Something the team found itself, like a bug.</div>}
        {kind === 'client' && <>
          {list.length > 0 && <Select value={client} onChange={v => { if (v === -1) { setAdding(true); setClient(0) } else setClient(v) }} label="Client" placeholder="Choose the client…" searchable
            options={[...list.map(c => ({ value: c.id, label: c.name })), { value: -1, label: '+ New client…' }].filter(o => o.value !== -1 || !adding)}
            renderValue={o => o ? o.label : 'Choose the client…'} />}
          {adding && <div className="row"><input value={name} onChange={e => setName(e.target.value)} placeholder="New client, e.g. VS&Co" autoFocus
            onKeyDown={e => { if (e.key === 'Enter') { e.preventDefault(); add() } }} /><button type="button" className="btn sm" onClick={add} disabled={!name.trim()}>Add</button></div>}
        </>}
        {kind !== '' && <input value={user} onChange={e => setUser(e.target.value)} placeholder={kind === 'client' ? 'Which user there (optional), e.g. PD-Sampling' : 'Who found it (optional)'} />}
        <div className="row"><span className="spacer" /><button type="button" className="btn sm" onClick={onClose}>Cancel</button><button type="submit" className="btn primary sm">Save</button></div>
      </form>
    </Popover>
  )
}
