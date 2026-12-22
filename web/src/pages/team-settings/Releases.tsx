// Team settings → Releases: switch release tracking on, which repository's
// releases are production pushes, the Slack channel for the release message,
// who ticks "Users told", past releases, and the team's clients.
import { useState, type ReactNode } from 'react'
import { Link } from 'react-router-dom'
import { api, V1 } from '../../lib/api'
import { useApp } from '../../lib/app-context'
import { ago } from '../../lib/format'
import type { FlagEnv, ReleaseSettings, TeamClient } from '../../lib/releases'
import { getTeamTestSteps, putTeamTestSteps } from '../../lib/test-steps'
import { Icon } from '../../components/icons'
import { PersonAvatar, personName } from '../../components/issue-bits'
import { Select } from '../../components/Select'
import { Confirm, Empty, errMsg, Field, Loading, MenuButton, Prompt, Spinner, Switch, useAsync, useToast } from '../../components/ui'
import { Section, StatusDot } from '../settings/common'
import { ReadOnly, type TabProps } from './common'

interface SettingsOut { settings: ReleaseSettings; slack_channels: { id: number; name: string }[]; has_github_token: boolean; repos: string[]; last_check: { at: string; error: string; found: number } | null; email_ready?: boolean }

export function ReleasesTab({ team, admin, canWrite }: TabProps) {
  const app = useApp()
  const { toast } = useToast()
  const data = useAsync(() => api.get<SettingsOut>(`${V1}/teams/${team.key}/releases/settings`), [team.key])
  const [repo, setRepo] = useState<string | null>(null)
  const [branch, setBranch] = useState<string | null>(null)
  const [count, setCount] = useState(10)
  const [markTold, setMarkTold] = useState(true)
  const [importing, setImporting] = useState(false)
  if (data.error) return <div className="callout danger"><Icon name="alert" size={15} /><span>{/404|not found/i.test(data.error) ? 'This workspace has no Releases yet: it needs Pocket Projects 0.65 or newer.' : data.error}</span></div>
  if (!data.data) return <Loading />
  const { settings: st, slack_channels: channels, has_github_token: hasToken, repos, last_check: lastCheck, email_ready: emailReady } = data.data
  const save = async (body: Record<string, unknown>, ok?: string) => {
    try {
      const r = await api.put<{ settings: ReleaseSettings }>(`${V1}/teams/${team.key}/releases/settings`, body)
      data.setData({ ...data.data!, settings: r.settings })
      await app.reload()
      if (ok) toast(ok)
    } catch (e) { toast(errMsg(e), 'err') }
  }
  const repoValue = repo ?? st.repo, branchValue = branch ?? st.branch
  const labels = (team.labels || []).filter(l => !l.is_group)
  const skip = new Set(st.skip_labels || [])
  const members = (team.members || []).filter(m => m.role !== 'guest')
  const announcers = new Set(st.announcers)
  const testers = new Set(st.testers || [])
  const approvers = new Set(st.page_approvers || [])
  const readPast = async () => {
    setImporting(true)
    try {
      const r = await api.post<{ releases: number; issues: number; notes: string[] }>(`${V1}/teams/${team.key}/releases/import`, { count, mark_told: markTold })
      toast(r.releases ? `Read ${r.releases} release${r.releases === 1 ? '' : 's'} with ${r.issues} issue${r.issues === 1 ? '' : 's'}` : 'No new releases to read')
      if (r.notes.length) toast(r.notes.slice(0, 3).join(' · '), 'err')
    } catch (e) { toast(errMsg(e), 'err') } finally { setImporting(false) }
  }

  return (
    <div className="stack loose">
      {!admin && <ReadOnly what="release tracking" />}
      <Section title="Release tracking" sub="After Done: is it tested, is it live on production and since when, and have users been told? Releases set themselves from GitHub; Tested is one tick; Users told is for the announcers.">
        <div className="stack">
          <label className="row"><Switch label="Track releases" checked={st.enabled} disabled={!admin} onChange={v => save({ enabled: v }, v ? 'Release tracking is on: the team has a Releases tab' : 'Release tracking is off')} />
            <span>Track releases {st.enabled && <Link to={`/team/${team.key}/releases`} className="small">Open the Releases tab</Link>}</span></label>
          {st.enabled && <div className="stack">
            <Field label="Production repository" help="A release published in this GitHub repository is a push to production. Its tag is the version (v3.17.1).">
              <div className="row">
                <input value={repoValue} onChange={e => setRepo(e.target.value)} placeholder="owner/name, e.g. athenastudioAI/athena" disabled={!admin} spellCheck={false} />
                {admin && repo !== null && repo !== st.repo && <button className="btn sm primary" onClick={async () => { await save({ repo: repoValue }, 'Repository saved'); setRepo(null) }}>Save</button>}
              </div>
              {admin && !st.repo && repos.length > 0 && <div className="chips mt">{repos.slice(0, 6).map(r => <button key={r} type="button" className="chip" onClick={() => save({ repo: r }, 'Repository saved')}>{r}</button>)}</div>}
            </Field>
            <Field label="Development branch" help="Where pull requests are merged before they go live. What is merged there since the last release shows as “Next release”. Empty = the repository’s default branch.">
              <div className="row">
                <input value={branchValue} onChange={e => setBranch(e.target.value)} placeholder="development" disabled={!admin} spellCheck={false} />
                {admin && branch !== null && branch !== st.branch && <button className="btn sm primary" onClick={async () => { await save({ branch: branchValue.trim() }, 'Branch saved'); setBranch(null) }}>Save</button>}
              </div>
            </Field>
            <Field label="Labels that need no release" help="Issues with one of these labels (e.g. Non-code) are done when they are done: they never wait for a release. A single issue can also be ticked “No release needed”.">
              {labels.length ? <div className="chips">
                {labels.map(l => <button key={l.id} type="button" disabled={!admin} className={`chip ${skip.has(l.id) ? 'active' : ''}`}
                  onClick={() => save({ skip_labels: skip.has(l.id) ? st.skip_labels.filter(x => x !== l.id) : [...(st.skip_labels || []), l.id] })}>
                  <span className="label-dot" style={{ background: l.color }} />{l.name}{skip.has(l.id) && <Icon name="check" size={12} />}</button>)}
              </div> : <div className="muted small">The team has no labels.</div>}
            </Field>
            <Field label="Slack channel for release messages" help={<>“New release on production – v3.17.1 … these issues are now live”, right after each release. Channels are added in <Link to={`/team/${team.key}/settings/integrations`}>Integrations → Slack</Link>.</>}>
              <Select value={st.slack_channel_id || 0} disabled={!admin} label="Slack channel" onChange={v => save({ slack_channel_id: v }, v ? 'Release messages go to Slack' : 'No Slack message for releases')}
                options={[{ value: 0, label: 'No Slack message' }, ...channels.map(c => ({ value: c.id, label: c.name }))]} />
            </Field>
            <Field label="Who ticks “Users told”" help="Only these people can tick it (and only once an issue is tested and live). Nobody chosen = the team’s admins.">
              <div className="chips">
                {members.map(m => <button key={m.id} type="button" disabled={!admin} className={`chip ${announcers.has(m.id) ? 'active' : ''}`}
                  onClick={() => save({ announcers: announcers.has(m.id) ? st.announcers.filter(x => x !== m.id) : [...st.announcers, m.id] })}>
                  <PersonAvatar person={m} size={16} />{personName(m)}{announcers.has(m.id) && <Icon name="check" size={12} />}</button>)}
              </div>
            </Field>
            <Field label="User testers" help="After the engineer’s Tested, these people test it from the users’ side and tick User tested. With testers chosen, an issue is ready to announce only once both ticks are there; they see a To test list and get a reminder the day before their testing days run out. Nobody chosen = no user testing.">
              <div className="chips">
                {members.map(m => <button key={m.id} type="button" disabled={!admin} className={`chip ${testers.has(m.id) ? 'active' : ''}`}
                  onClick={() => save({ testers: testers.has(m.id) ? (st.testers || []).filter(x => x !== m.id) : [...(st.testers || []), m.id] })}>
                  <PersonAvatar person={m} size={16} />{personName(m)}{testers.has(m.id) && <Icon name="check" size={12} />}</button>)}
              </div>
            </Field>
            {testers.size > 0 && <Field label="Days to test" help="How long user testers have after the engineer tested it. The reminder comes the day before the last day.">
              <Select value={st.test_days || 7} disabled={!admin} label="Days to test" onChange={v => save({ test_days: v }, `${v} days to test`)}
                options={[3, 5, 7, 10, 14].map(n => ({ value: n, label: `${n} days` }))} />
            </Field>}
            {testers.size > 0 && <label className="row"><Switch label="E-mail the daily list" checked={st.test_email !== false} disabled={!admin}
              onChange={v => save({ test_email: v }, v ? 'The testers get the daily list by e-mail too' : 'The daily list stays in the inbox')} />
              <span>E-mail the testers their daily list <span className="muted small">({emailReady ? 'what to test by tomorrow first, with links; also in their inbox' : 'this server can’t send e-mail yet: set SMTP_HOST, SMTP_USER, SMTP_PASSWORD and SMTP_FROM; until then the list goes to their inbox'})</span></span></label>}
            <label className="row"><Switch label="Engineer tested from checks" checked={!!st.auto_tested} disabled={!admin}
              onChange={v => save({ auto_tested: v }, v ? 'Engineer tested is ticked once a done issue’s pull requests are merged and their checks passed' : 'Engineer tested is ticked by hand only')} />
              <span>Tick Engineer tested when the checks pass <span className="muted small">(a done issue whose pull requests are all merged and whose checks all passed; issues without checks or with a failed one stay for the engineer)</span></span></label>
            <div className="ui-magic">
              <div className="ui-sublabel">What it needs</div>
              <ul>
                <li><StatusDot status={hasToken ? 'ok' : 'warn'} /><span>{hasToken ? 'A GitHub token is saved: the commits of each release can be read.' : <>A GitHub token, to read which pull requests a release carries: <Link to={`/team/${team.key}/settings/integrations`}>Integrations → Pull request status</Link>.</>}</span></li>
                <li><StatusDot status={st.repo ? 'ok' : 'warn'} /><span>{st.repo ? <>Releases of <b>{st.repo}</b> count.</> : 'The production repository (above).'}</span></li>
                <li><StatusDot status={lastCheck ? (lastCheck.error ? 'error' : 'ok') : 'off'} /><span>{lastCheck ? (lastCheck.error ? <>Last check of GitHub ({ago(lastCheck.at)}) failed: {lastCheck.error}</> : <>GitHub was checked {ago(lastCheck.at)}{lastCheck.found ? `: ${lastCheck.found} new release${lastCheck.found === 1 ? '' : 's'}` : ''}.</>) : 'GitHub is asked for new releases every 3 minutes.'} A webhook is faster when GitHub can reach this box: tick <b>Releases</b> on the repository’s webhook (<Link to={`/team/${team.key}/settings/integrations`}>Integrations → Forgejo and GitHub</Link>).</span></li>
                <li><Icon name="info" size={14} /><span>Issues of a release: the pull requests merged since the release before it (linked to issues, or with the issue’s ID in their branch or title), and IDs in commit titles. An issue with sub-issues is live once all of them are. Pull requests that match no issue are listed on the Releases tab, to link or ignore.</span></li>
              </ul>
            </div>
          </div>}
        </div>
      </Section>

      {st.enabled && <TestStepsSettings teamKey={team.key} admin={admin} testers={members.filter(m => testers.has(m.id)).map(m => personName(m))} />}

      {st.enabled && <FlagEnvs teamKey={team.key} admin={admin} envs={st.flag_envs || []} ready={!!st.repo && hasToken}
        onSave={async envs => { await save({ flag_envs: envs }, envs.length ? 'Saved: the flags are read now' : 'Feature flags are off') }} />}

      {st.enabled && st.page_file !== undefined && <PageSettings admin={admin} file={st.page_file} ready={!!st.repo && hasToken} onSave={f => save({ page_file: f }, f ? 'Saved: page changes show on Next release' : 'Page changes are off')}>
        <Field label="Who gives the OK" help="One of them is enough. Nobody chosen = the team’s admins.">
          <div className="chips">
            {members.map(m => <button key={m.id} type="button" disabled={!admin} className={`chip ${approvers.has(m.id) ? 'active' : ''}`}
              onClick={() => save({ page_approvers: approvers.has(m.id) ? (st.page_approvers || []).filter(x => x !== m.id) : [...(st.page_approvers || []), m.id] })}>
              <PersonAvatar person={m} size={16} />{personName(m)}{approvers.has(m.id) && <Icon name="check" size={12} />}</button>)}
          </div>
        </Field>
      </PageSettings>}

      {st.enabled && admin && <Section title="Past releases" sub="Read the repository’s last releases from GitHub, so the history and “live on prod” are there from day one. Nothing is posted in Slack.">
        <div className="row wrap">
          <Select value={count} onChange={setCount} label="How many" options={[3, 5, 10, 20, 30].map(n => ({ value: n, label: `Last ${n} releases` }))} />
          <label className="row small"><input type="checkbox" checked={markTold} onChange={e => setMarkTold(e.target.checked)} />Users already know about them</label>
          <button className="btn" disabled={importing || !st.repo || !hasToken} onClick={readPast}>{importing ? <Spinner /> : <Icon name="download" size={14} />}Read past releases</button>
        </div>
        {(!st.repo || !hasToken) && <div className="muted small mt">Needs the repository and a GitHub token first.</div>}
      </Section>}

      {st.enabled && <Clients teamKey={team.key} admin={admin} canWrite={canWrite} />}
    </div>
  )
}

function Clients({ teamKey, admin, canWrite }: { teamKey: string; admin: boolean; canWrite: boolean }) {
  const { toast } = useToast()
  const list = useAsync(() => api.get<TeamClient[]>(`${V1}/teams/${teamKey}/clients`), [teamKey])
  const [name, setName] = useState('')
  const [rename, setRename] = useState<TeamClient | null>(null)
  const [del, setDel] = useState<TeamClient | null>(null)
  const add = async () => {
    if (!name.trim()) return
    try { await api.post(`${V1}/teams/${teamKey}/clients`, { name }); setName(''); list.reload() } catch (e) { toast(errMsg(e), 'err') }
  }
  return (
    <Section title="Clients" sub="Who issues can be requested by (besides Internal). Members add them here or right on an issue.">
      {canWrite && <form className="row" onSubmit={e => { e.preventDefault(); add() }}>
        <input value={name} onChange={e => setName(e.target.value)} placeholder="New client, e.g. VS&Co" />
        <button type="submit" className="btn" disabled={!name.trim()}><Icon name="plus" size={14} />Add</button>
      </form>}
      {!list.data ? <Loading /> : !list.data.length ? <Empty title="No clients yet" icon="users">Add the clients that ask for work.</Empty> : (
        <div className="set-people mt">
          {list.data.map(c => (
            <div key={c.id} className="set-person">
              <span className="set-token-ico"><Icon name="briefcase" size={15} /></span>
              <div className="grow"><div className="set-person-name">{c.name}</div><div className="muted small">{c.issues} issue{c.issues === 1 ? '' : 's'}</div></div>
              {admin && <MenuButton label={`More for ${c.name}`} align="right" className="btn ghost icon-only sm" items={[
                { label: 'Rename…', icon: 'edit', onSelect: () => setRename(c) }, 'sep',
                { label: 'Delete…', icon: 'trash', danger: true, onSelect: () => setDel(c) },
              ]}><Icon name="more" size={16} /></MenuButton>}
            </div>
          ))}
        </div>
      )}
      {rename && <Prompt title={`Rename ${rename.name}`} value={rename.name} onClose={() => setRename(null)}
        onDone={async v => { const c = rename; setRename(null); try { await api.patch(`${V1}/teams/${teamKey}/clients/${c.id}`, { name: v }); list.reload() } catch (e) { toast(errMsg(e), 'err') } }} />}
      {del && <Confirm title={`Delete ${del.name}?`} confirmLabel="Delete" message={del.issues ? `${del.issues} issue${del.issues === 1 ? '' : 's'} keep “Client” but lose the name.` : 'No issue uses it.'}
        onCancel={() => setDel(null)} onConfirm={async () => { const c = del; setDel(null); try { await api.del(`${V1}/teams/${teamKey}/clients/${c.id}`); list.reload() } catch (e) { toast(errMsg(e), 'err') } }} />}
    </Section>
  )
}

/** Test steps: what every test needs to know. Each person writes an issue's
 *  "How to test" with their own Pocket AI; nothing is written by itself. */
function TestStepsSettings({ teamKey, admin, testers }: { teamKey: string; admin: boolean; testers: string[] }) {
  const { toast } = useToast()
  const data = useAsync(() => getTeamTestSteps(teamKey), [teamKey])
  const [guide, setGuide] = useState<string | null>(null)
  if (data.error || !data.data) return null // an older connected instance has no test steps
  const st = data.data
  const save = async (body: { guide?: string }, ok: string) => {
    try { data.setData(await putTeamTestSteps(teamKey, body)); toast(ok) } catch (e) { toast(errMsg(e), 'err') }
  }
  const who = testers.length ? testers.join(' and ') : 'the testers'
  const guideValue = guide ?? st.guide
  return (
    <Section title="Test steps" sub={`Every issue can carry a “How to test”: where to go, what to do and what you should see, in plain words, so ${who} don’t have to work it out from the ticket. Whoever asks for it has it written by their own Pocket AI (Pocket AI → Just for you) from the ticket, its pull requests and the screens they change; anyone on the team can correct it or write it by hand.`}>
      <div className="stack">
        <Field label="For every test" help="What a tester needs for any ticket: where the app to test is, which account to use, where a feature flag is on. Pocket AI puts it under “Before you start”.">
          <textarea value={guideValue} onChange={e => setGuide(e.target.value)} rows={4} maxLength={4000} disabled={!admin}
            placeholder={'Test on https://dev.example.com (the development environment), signed in with your own account.\nNew features are behind a flag: they are on there, not in production.'} />
          {admin && guide !== null && guide !== st.guide && <div className="row mt"><span className="spacer" /><button type="button" className="btn sm" onClick={() => setGuide(null)}>Cancel</button>
            <button type="button" className="btn primary sm" onClick={async () => { await save({ guide: guideValue }, 'Saved: the next test steps use it'); setGuide(null) }}>Save</button></div>}
        </Field>
      </div>
    </Section>
  )
}

/** Page changes: the file the app's menu is written in, and who gives the OK. */
function PageSettings({ admin, file, ready, onSave, children }: { admin: boolean; file: string; ready: boolean; onSave: (file: string) => Promise<void>; children: ReactNode }) {
  const [draft, setDraft] = useState<string | null>(null)
  const value = draft ?? file
  return (
    <Section title="Page changes" sub="So the app’s menu doesn’t grow by itself: Next release lists every page it adds, renames, moves or removes, with who sees it, and warns until someone gives the OK. It is a warning only; it doesn’t stop a release.">
      <div className="stack">
        <Field label="Menu file" help="The file in the production repository where the app’s menu is written (TypeScript or JavaScript, one entry per page with its id and label). It is compared between the last release and the development branch. Empty = off.">
          <div className="row">
            <input value={value} onChange={e => setDraft(e.target.value)} placeholder="apps/web/src/nav-config.ts" disabled={!admin} spellCheck={false} />
            {admin && draft !== null && draft.trim() !== file && <button type="button" className="btn sm primary" onClick={async () => { await onSave(draft.trim()); setDraft(null) }}>Save</button>}
          </div>
          {!ready && <div className="muted small mt">Needs the repository and a GitHub token first.</div>}
        </Field>
        {file && children}
        {file && <div className="muted xsmall">A pull request can say it too, in its description: <code>New page: Open items, everyone</code> or <code>New page: Costs, admins</code>. If that and the menu don’t match, the change gets a warning.</div>}
      </div>
    </Section>
  )
}

/** Where the feature flags live: per environment, the branch or tag and the
 *  env files read in order (later ones override earlier ones). */
function FlagEnvs({ teamKey, admin, envs, ready, onSave }: { teamKey: string; admin: boolean; envs: FlagEnv[]; ready: boolean; onSave: (envs: FlagEnv[]) => Promise<void> }) {
  const { toast } = useToast()
  const [draft, setDraft] = useState<FlagEnv[] | null>(null)
  const [guessing, setGuessing] = useState(false)
  const list = draft ?? envs
  const dirty = draft !== null && JSON.stringify(draft) !== JSON.stringify(envs)
  const set = (i: number, patch: Partial<FlagEnv>) => setDraft(list.map((e, j) => j === i ? { ...e, ...patch } : e))
  const guess = async () => {
    setGuessing(true)
    try {
      const r = await api.get<{ files: string[]; envs: FlagEnv[] }>(`${V1}/teams/${teamKey}/releases/flags/suggest`)
      if (!r.envs.length) toast(r.files.length ? `Found ${r.files.join(', ')}, but no development or production file: add them by hand` : 'No .env files at the repository’s root', 'err')
      else setDraft(r.envs)
    } catch (e) { toast(errMsg(e), 'err') } finally { setGuessing(false) }
  }
  return (
    <Section title="Feature flags" sub="A feature can be live but switched off. Name where the flags are set: every NAME=true / NAME=false line of these files is a flag. The Releases tab then shows each flag per environment, each issue’s flag (found in its pull requests, or set on the issue) and keeps issues whose flag is off in production out of Ready to announce.">
      <div className="stack">
        {!list.length && <div className="muted small">No environments yet: flags are not tracked.</div>}
        {list.map((e, i) => (
          <div key={i} className="rel-env">
            <div className="row wrap">
              <input value={e.name} onChange={ev => set(i, { name: ev.target.value })} placeholder="Name, e.g. Production" disabled={!admin} aria-label="Environment name" className="rel-env-name" />
              <label className="row small"><input type="checkbox" checked={e.prod} disabled={!admin} onChange={ev => set(i, { prod: ev.target.checked })} />Production (users see it)</label>
              <input value={e.ref} onChange={ev => set(i, { ref: ev.target.value })} disabled={!admin} spellCheck={false} aria-label="Branch or tag" className="rel-env-ref"
                placeholder={e.prod ? 'Tag: the last release' : 'Branch: the development branch'} />
              {admin && <button type="button" className="btn ghost icon-only sm" aria-label={`Remove ${e.name}`} onClick={() => setDraft(list.filter((_, j) => j !== i))}><Icon name="trash" size={14} /></button>}
            </div>
            <input value={e.files.join(', ')} onChange={ev => set(i, { files: ev.target.value.split(',').map(f => f.trim()) })} disabled={!admin} spellCheck={false}
              placeholder=".env.shared.template, .env.production.template" aria-label="Env files, in order" />
          </div>
        ))}
        {admin && <div className="row wrap">
          <button type="button" className="btn sm" onClick={() => setDraft([...list, { name: list.some(e => e.prod) ? 'Development' : 'Production', ref: '', files: [], prod: !list.some(e => e.prod) }])}><Icon name="plus" size={13} />Add environment</button>
          <button type="button" className="btn ghost sm" disabled={!ready || guessing} onClick={guess} title={ready ? 'Look at the .env files at the repository’s root' : 'Needs the repository and a GitHub token'}>{guessing ? <Spinner size={11} /> : <Icon name="sparkle" size={13} />}Find the env files</button>
          <span className="spacer" />
          {dirty && <><button type="button" className="btn sm" onClick={() => setDraft(null)}>Cancel</button>
            <button type="button" className="btn primary sm" onClick={async () => { await onSave(list.map(e => ({ ...e, files: e.files.filter(Boolean) }))); setDraft(null) }}>Save</button></>}
        </div>}
        <div className="muted xsmall">Files are read in the order given (a shared file first, then the environment’s own). Production without a tag reads the last release, development without a branch reads the development branch. Flags are read again every 30 minutes and after each release.</div>
      </div>
    </Section>
  )
}
