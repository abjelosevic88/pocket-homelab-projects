import { Fragment, useState } from 'react'
import { Link } from 'react-router-dom'
import { api, V1 } from '../lib/api'
import { useApp } from '../lib/app-context'
import { daysSince, flagFromWords, flagWord, relDateTime, relDay, type FlagsView, type OpenFlagIssue, type ShipRow } from '../lib/releases'
import { PersonAvatar, personName } from '../components/issue-bits'
import type { FlagComparison } from '../lib/remotes'
import type { Team } from '../lib/types'
import { Icon } from '../components/icons'
import { copyText, errMsg, Spinner, useToast } from '../components/ui'
import '../styles/release-flags.css'

type Flag = FlagsView['list'][number]
type Scope = 'next' | 'behind' | 'issues' | 'all'
type Sort = 'feature' | 'age'
type Props = { team: Team; flags: FlagsView; byId: Map<number, ShipRow>; canRead: boolean; onRead: () => void }

// Keep the original key available for lookup and copying. Only strip common
// switch conventions, never a negative prefix such as DISABLE_.
const acronyms = new Set(['AI', 'API', 'CSV', 'ID', 'PDF', 'ROI', 'SQL', 'SSO', 'UI', 'URL', 'UX'])
function displayName(key: string) {
  const words = key.replace(/^ENABLE_/, '').replace(/^IS_(.+)_ENABLED$/, '$1').replace(/_ENABLED$/, '')
  const name = words.split('_').filter(Boolean).map(w => acronyms.has(w) ? w : w.toLowerCase()).join(' ')
  return name ? name[0].toUpperCase() + name.slice(1) : key
}

// Only the table compares this pair. Release decisions and issue editing
// still use the complete set of environments supplied by the team.
export function compareFlags(flags: FlagsView, pair?: FlagComparison): FlagsView {
  if (!pair) return flags
  const development = flags.envs.find(e => !e.prod && e.name === pair.development)
  const production = flags.envs.find(e => e.prod && e.name === pair.production)
  if (!development || !production) return flags
  const list = flags.list.flatMap(f => {
    const dev = f.envs[development.name] || 'unset'
    const prod = f.envs[production.name] || 'unset'
    if (dev === 'unset' && prod === 'unset') return []
    const behind_since = dev === 'on' && prod !== 'on' ? f.changed[development.name] || f.behind_since : undefined
    return [{ ...f, dev, prod, behind_since }]
  })
  return { envs: [{ ...development, label: pair.development_label }, production], list }
}

const limited = (f: Flag) => f.dev === 'on' && f.prod !== 'on'
const envLabel = (env: FlagsView['envs'][number]) =>
  env.prod && !/\bprod(uction)?\b/i.test(env.name) ? `${env.name} (live)` : env.label || env.name

export default function FlagsPanel({ team, flags, byId, canRead, onRead }: Props) {
  const { toast } = useToast()
  const app = useApp()
  const shipping = flags.list.filter(f => (f.next || []).length > 0)
  const [scope, setScope] = useState<Scope>(() => shipping.length ? 'next' : 'behind')
  const [q, setQ] = useState('')
  const [reading, setReading] = useState(false)
  const [open, setOpen] = useState('')
  const [sort, setSort] = useState<Sort>('age')
  const [descending, setDescending] = useState(true)
  const openById = new Map<number, OpenFlagIssue>((flags.open || []).map(o => [o.id, o]))
  const hidden = shipping.filter(f => f.prod !== 'on')
  const scopes = [
    { id: 'next', label: 'In next release', items: shipping },
    { id: 'behind', label: 'Limited access', items: flags.list.filter(limited) },
    { id: 'issues', label: 'With issues', items: flags.list.filter(f => f.issues.length > 0) },
    { id: 'all', label: 'All flags', items: flags.list },
  ] as const
  const base = scopes.find(o => o.id === scope)?.items ?? []
  const query = q.trim().toLowerCase()
  const rows = base.map(flag => ({ flag, name: displayName(flag.name) }))
    .filter(({ name, flag }) => !query || name.toLowerCase().includes(query) || flag.name.toLowerCase().includes(query)
      || flag.issues.some(id => (byId.get(id)?.identifier || openById.get(id)?.identifier || `Issue #${id}`).toLowerCase().includes(query)))
    .sort((a, b) => {
      if (sort === 'age') {
        const x = a.flag.behind_since, y = b.flag.behind_since
        if (Boolean(x) !== Boolean(y)) return x ? -1 : 1
        if (x && y && x !== y) return descending ? x.localeCompare(y) : y.localeCompare(x)
      }
      return a.name.localeCompare(b.name) * (sort === 'feature' && descending ? -1 : 1)
    })
  const errors = flags.envs.filter(e => e.error)
  const lastRead = flags.envs.map(e => e.read_at).filter(Boolean).sort()[0]
  const read = async () => {
    setReading(true)
    try {
      await api.post(`${V1}/teams/${team.key}/releases/flags/read`, {})
      toast('Feature flags refreshed')
      onRead()
    } catch (e) { toast(errMsg(e), 'err') } finally { setReading(false) }
  }
  const copy = async (key: string) => {
    if (await copyText(key)) toast('Flag name copied', 'ok')
    else toast('Couldn’t copy the flag name', 'err')
  }
  const sortHeader = (column: Sort, label: string) => (
    <th scope="col" aria-sort={sort === column ? descending ? 'descending' : 'ascending' : undefined}>
      <button type="button" onClick={() => {
        setDescending(sort === column ? !descending : column === 'age')
        setSort(column)
      }}>
        {label}<Icon name={sort === column && descending ? 'arrow-down' : 'arrow-up'} size={13} />
      </button>
    </th>
  )
  /** One issue behind the flag: where it is on its way to users, its tests, how it got the flag. */
  const issueRow = (id: number, inNext: boolean) => {
    const x = byId.get(id), o = openById.get(id)
    const ident = x?.identifier || o?.identifier || `Issue #${id}`
    const owner = app.person((x?.assignee_id ?? o?.assignee_id) || null)
    const from = x?.flag_from || o?.flag_from
    const where = inNext ? <span className="flag-where next">Next release</span>
      : x?.told_at ? <span className="flag-where told">Announced</span>
      : x?.release_id ? <span className="flag-where live">Live in {x.version}</span>
      : o ? <span className="flag-where open">{o.state_name}</span>
      : x?.state_type === 'completed' ? <span className="flag-where">Done, not released</span>
      : <span className="flag-where">{x?.state_name || ''}</span>
    const tests = x && (x.tested_at || x.user_tested_at) ? [x.tested_at && 'engineer', x.user_tested_at && 'user'].filter(Boolean).join(' + ') + ' tested' : ''
    return <li key={id}>
      <Link to={`/issue/${ident}`} className="flag-issue">
        <span className="rel-id">{ident}</span><span className="flag-issue-title">{x?.title || o?.title || ''}</span>
      </Link>
      <span className="flag-issue-meta">
        {where}
        {tests && <span className="rel-ok"><Icon name="check" size={12} />{tests}</span>}
        {owner && <span className="flag-owner"><PersonAvatar person={owner} size={15} />{personName(owner)}</span>}
        {from && <span className="muted" title="How the issue got this flag">{flagFromWords(from)}</span>}
      </span>
    </li>
  }
  const showAge = scope === 'behind'
  const columns = 2 + flags.envs.length + Number(showAge)
  return <section className="flag-panel" aria-label="Feature availability">
    <div className="flag-bar">
      <div className="flag-tabs" role="group" aria-label="Show flags">
        {scopes.map(o => <button key={o.id} type="button" aria-pressed={o.id === scope} onClick={() => {
          if (scope === o.id) return
          setScope(o.id)
          setOpen('')
          setSort(o.id === 'behind' ? 'age' : 'feature')
          setDescending(o.id === 'behind')
        }}>{o.label}<span>{o.items.length}</span></button>)}
      </div>
      <div className="rel-tools">
        <label className="rel-find"><Icon name="search" size={15} />
          <input type="search" value={q} onChange={e => setQ(e.target.value)} placeholder="Find a flag" aria-label="Search features or flags" />
        </label>
        {canRead && <button type="button" className="btn" disabled={reading} onClick={read} title={lastRead ? `Last checked ${relDateTime(lastRead)}` : undefined}>
          {reading ? <Spinner size={14} /> : <Icon name="refresh" size={14} />}Refresh
        </button>}
      </div>
    </div>
    {errors.length > 0 && <div className="callout danger" role="alert"><Icon name="alert" size={15} /><span>{errors.map(e => `${envLabel(e)}: ${e.error}`).join(' · ')}</span></div>}
    {scope === 'next' && hidden.length > 0 && <div className="callout warn" role="status"><Icon name="alert-triangle" size={16} /><span>
      <strong>{hidden.length === 1 ? '1 flag' : `${hidden.length} flags`} of the next release {hidden.length === 1 ? 'isn’t' : 'aren’t'} fully on in production</strong>: users won’t (all) see {hidden.reduce((n, f) => n + (f.next || []).length, 0) === 1 ? 'that change' : 'those changes'} after the push. {hidden.map(f => f.name).join(', ')}.
    </span></div>}
    <p className="flag-caption">{scope === 'next'
      ? 'The flags of the changes going out with the next push. Open a flag for all its issues: in the next release, live, or still in progress.'
      : showAge
      ? 'These features are on in development but aren’t fully live yet. Waiting time starts when they’re turned on in development.'
      : 'Compare where each feature is on. Open a feature for its exact flag name and every issue behind it.'}</p>
    {!rows.length ? <div className="rel-empty" role="status">
      {!flags.list.length ? lastRead ? 'No feature flags found.' : 'Waiting for the first check.'
        : query ? 'No features match this search.' : scope === 'next' ? 'No change in the next release has a feature flag.' : showAge ? 'No features have limited access.' : 'No features have linked issues.'}
      {query && <button type="button" className="link-btn" onClick={() => setQ('')}>Clear search</button>}
    </div> : <table data-envs={flags.envs.length} className={`flag-table ${flags.envs.length > 4 ? 'many-envs' : ''}`} aria-label="Features by environment">
      <thead><tr>
        {sortHeader('feature', 'Feature')}
        {flags.envs.map(e => <th key={e.name} scope="col" title={`${e.files.join(' + ')} at ${e.read_ref || e.ref || '…'}`}>{envLabel(e)}</th>)}
        {showAge && sortHeader('age', 'Waiting')}
        <th scope="col">Linked issues</th>
      </tr></thead>
      <tbody>{rows.map(({ flag: f, name }) => {
        const expanded = open === f.name
        const toggle = () => setOpen(expanded ? '' : f.name)
        const days = f.behind_since ? daysSince(f.behind_since) : null
        return <Fragment key={f.name}>
          <tr className="flag-row">
            <th scope="row">
              <button type="button" title={f.name} onClick={toggle} aria-expanded={expanded}>
                <Icon name={expanded ? 'chevron-down' : 'chevron-right'} size={15} />{name}
              </button>
            </th>
            {flags.envs.map(e => {
              const state = f.envs[e.name] || 'unset'
              return <td key={e.name} className="flag-env" data-label={envLabel(e)} title={f.changed[e.name] ? `Since ${relDay(f.changed[e.name])}` : undefined}>
                <span className={`flag-value ${state}`}><Icon name={state === 'on' ? 'check' : state === 'off' ? 'minus' : 'circle'} size={13} />{flagWord(state)}</span>
              </td>
            })}
            {showAge && <td className="flag-age" data-label="Waiting" title={f.behind_since ? `Since ${relDay(f.behind_since)}` : undefined}>
              {days === null ? 'Unknown' : days === 0 ? 'Today' : `${days} day${days === 1 ? '' : 's'}`}
            </td>}
            <td className="flag-links" data-label="Linked issues">
              {f.issues.length > 0 ? <button type="button" aria-expanded={expanded} onClick={toggle}>
                {f.issues.length === 1 ? (byId.get(f.issues[0])?.identifier || openById.get(f.issues[0])?.identifier || '1 issue') : `${f.issues.length} issues`}
                {(f.next || []).length > 0 && <span className="flag-next">{(f.next || []).length} in next release</span>}
                <Icon name={expanded ? 'chevron-up' : 'chevron-down'} size={12} />
              </button> : <span className="muted">None</span>}
            </td>
          </tr>
          {expanded && <tr className="flag-more"><td colSpan={columns}>
            <div className="flag-key"><code>{f.name}</code>
              <button className="btn ghost icon-only sm" type="button" title="Copy flag name" aria-label="Copy flag name" onClick={() => copy(f.name)}><Icon name="copy" size={14} /></button>
            </div>
            {f.issues.length > 0 ? <ul className="flag-issues" aria-label={`Issues behind ${f.name}`}>
              {[...f.issues].sort((a, b) => Number((f.next || []).includes(b)) - Number((f.next || []).includes(a))).map(id => issueRow(id, (f.next || []).includes(id)))}
            </ul> : <p className="muted small">No issue is linked to this flag yet. Name it in a pull request (“Feature flag: {f.name}”) or set it in an issue’s Release box.</p>}
            <div className="flag-dates">
              {!showAge && f.behind_since && <span>Waiting since {relDay(f.behind_since)}</span>}
              {flags.envs.map(e => <span key={e.name}>
                {envLabel(e)} · <span className={f.envs[e.name] === 'off' ? 'flag-value off' : undefined}>{flagWord(f.envs[e.name])}</span>{f.changed[e.name] && ` since ${relDay(f.changed[e.name])}`}
              </span>)}
            </div>
          </td></tr>}
        </Fragment>
      })}</tbody>
    </table>}
  </section>
}
