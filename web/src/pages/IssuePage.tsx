// One issue: /issue/:ref (identifier or id). Title, description, sub-issues,
// relations, attachments, contacts and activity on the left; properties, time,
// Pocket integrations (Code with Pocket AI too) and copy actions on the right (chips above the
// description on phones).
import React, { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { api, ApiError, V1 } from '../lib/api'
import { emitChange, useApp, useLive } from '../lib/app-context'
import { estimateLabel, fieldOn, isDone, parseMinutes, patchIssue, priorityLabel, STATE_TYPE_LABEL } from '../lib/issues'
import { Markdown, MarkdownLinks, toggleCheckbox } from '../lib/markdown'
import { addDays, fmtMinutes, shortDate, today } from '../lib/dates'
import { ago } from '../lib/format'
import type { Issue, IssueDetail, IssueRef, StateType, TimeEntry } from '../lib/types'
import { cachedIssue, cacheIssue, forgetIssue, knownIssue } from '../lib/issue-cache'
import { Icon } from '../components/icons'
import { DueChip, LabelPill, PersonAvatar, PriorityIcon, ProjectMark, StatusIcon, personName, useStateProgress } from '../components/issue-bits'
import { MarkdownEditor } from '../components/MarkdownEditor'
import { PickerMenu, PropertyPicker, TeamMark, useItems, type Prop } from '../components/pickers'
import { useIssuePatch } from '../components/IssueRow'
import { keysBusy } from '../components/Layout'
import { Select } from '../components/Select'
import { type Anchor, type MenuItem, Confirm, Empty, Field, Loading, Menu, Modal, copyText, rectOf, useIsMobile, useToast } from '../components/ui'
import { IssueSearchPicker } from '../components/issues/IssueSearch'
import { useTimerControl } from '../components/TimerControl'
import { currentOf, elapsedSecs, useTick, useTimer } from '../lib/timer'
import { IssueActivity, type ActivityHandle } from '../components/issue/IssueActivity'
import { Attachments, Contacts, EpicIssues, IssueNotes, Relations, SharedNotes, SubIssues, useUploader } from '../components/issue/IssueSections'
import { EpicBadge } from '../components/IssueRow'
import { LettersDialog } from '../components/Letters'
import { sharedNoteURL } from './SharedNotePage'
import { type DockTab, IssueDock, newDockKey } from '../components/issue/IssueDock'
import { openTab, setTabDocks, tabDocks, tabOf } from '../lib/tabs'
import { IssueDeploy, useIssueDeploy } from '../components/issue/Deploy'
import { copyIssueForAI } from '../lib/issue-copy'
import { StickyNote } from '../components/issue/StickyNote'
import { ReleaseBox } from '../components/issue/ReleaseBox'
import { TestStepsSection } from '../components/issue/TestSteps'
import { EpicPlanSection } from '../components/roadmap/EpicPlanSection'
import { MakeEpicDialog } from '../components/roadmap/MakeEpicDialog'
import { type EpicDraft, planBody } from '../components/roadmap/EpicFields'
import '../styles/releases.css'
import { CodeButton, CodeConversations, type CodePanel, sameConversation, CodePanelContext, CodeSide, type IssueCode, useIssueCode } from '../components/issue/CodeWithAI'
import '../styles/issues.css'

type SideProp = Prop | 'parent'

export default function IssuePage() {
  const { ref = '' } = useParams()
  const app = useApp()
  const navigate = useNavigate()
  const { toast } = useToast()
  const mobile = useIsMobile()
  // An issue opened lately shows at once as it was, and refreshes behind
  // (lib/issue-cache); one only a list knew shows its header meanwhile.
  const [d, setD] = useState<IssueDetail | null>(() => cachedIssue(ref) || null)
  const [err, setErr] = useState<{ status: number; msg: string } | null>(null)
  // only the latest answer counts: an earlier load (the issue before, or one a
  // live change overtook) never replaces what a newer one brought
  const seq = useRef(0)
  const load = useCallback(() => {
    const n = ++seq.current
    api.get<IssueDetail>(`${V1}/issues/${encodeURIComponent(ref)}`).then(x => { if (n === seq.current) { setD(x); setErr(null) } })
      .catch(e => {
        if (n !== seq.current) return
        if ((e as ApiError).status === 404) forgetIssue(ref)
        setErr({ status: (e as ApiError).status || 0, msg: (e as Error).message })
      })
  }, [ref])
  useEffect(() => { setD(cachedIssue(ref) || null); setErr(null); load() }, [load]) // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => { if (d) cacheIssue(d, ref) }, [d]) // eslint-disable-line react-hooks/exhaustive-deps
  // The panel beside the issue (replaces the properties while open): tabs of Pocket AI
  // conversations and notes
  const [docks, setDocks] = useState<DockTab[]>([])
  const [activeDock, setActiveDock] = useState('')
  const [dockVersion, setDockVersion] = useState(0)
  // a tab brings back its panel (phones have no tabs)
  useEffect(() => {
    const saved = mobile ? { docks: [], active: 0 } : tabDocks(ref)
    const list = saved.docks.map(t => ({ ...t, key: newDockKey() }))
    setDocks(list)
    setActiveDock(list[Math.min(saved.active, list.length - 1)]?.key || '')
  }, [ref]) // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => { if (d && !mobile) openTab(d.identifier, d.title, d.state_type, d.sticky) }, [d?.identifier, d?.title, d?.state_type, d?.sticky?.body, d?.sticky?.color, mobile]) // eslint-disable-line react-hooks/exhaustive-deps
  const [noteEdit, setNoteEdit] = useState(false)
  useEffect(() => setNoteEdit(false), [ref])
  useEffect(() => {
    if (d && !mobile) setTabDocks(d.identifier, docks.map(({ kind, url, title, id }) => ({ kind, url, title, id })), Math.max(0, docks.findIndex(t => t.key === activeDock)))
  }, [docks, activeDock, d?.identifier]) // eslint-disable-line react-hooks/exhaustive-deps
  const docksRef = useRef(docks)
  docksRef.current = docks
  const activeRef = useRef(activeDock)
  activeRef.current = activeDock
  // opens a conversation or a note in a tab: the one it already has, else a new one
  const openDock = useCallback((t: Omit<DockTab, 'key'>) => {
    const list = docksRef.current
    const had = list.find(x => x.kind === t.kind && (t.kind !== 'ai' ? x.id === t.id || x.url === t.url : sameConversation(x.url, t.url)))
    if (had) { setActiveDock(had.key); return }
    const tab = { ...t, key: newDockKey() }
    docksRef.current = [...list, tab]
    setDocks(docksRef.current)
    setActiveDock(tab.key)
  }, [])
  const closeDock = useCallback((key: string) => {
    const list = docksRef.current
    const i = list.findIndex(t => t.key === key)
    if (i < 0) return
    const rest = list.filter(t => t.key !== key)
    docksRef.current = rest
    setDocks(rest)
    if (activeRef.current === key) setActiveDock(rest[Math.min(i, rest.length - 1)]?.key || '')
  }, [])
  const code = useIssueCode(d, dockVersion)
  const deploy = useIssueDeploy(d)
  const breakdownRef = useRef<(() => void) | null>(null)
  const codePanel = useMemo<CodePanel>(() => ({
    open: (url, title, send = false) => openDock({ kind: 'ai', url, title, send }),
    close: url => { const t = docksRef.current.find(x => x.kind === 'ai' && sameConversation(x.url, url)); if (t) closeDock(t.key) },
    version: dockVersion,
  }), [dockVersion, openDock, closeDock])
  const noteOpen = docks.find(t => t.key === activeDock && t.kind === 'note')?.id
  const sharedOpen = docks.find(t => t.key === activeDock && t.kind === 'shared')?.id
  const openShared = useCallback((n: { id: number; title: string }) => {
    if (!d) return
    openDock({ kind: 'shared', url: sharedNoteURL(d.identifier, n.id), title: n.title, id: String(n.id) })
  }, [d, openDock])
  // A shared note linked in a comment or the description ([[) opens in the panel
  // beside the issue (on phones: its page); a team's shared note opens its page.
  const openLink = useCallback((path: string, label: string) => {
    const m = /^\/issue\/([^/]+)\/shared\/(\d+)$/.exec(path)
    if (!m || !d || mobile) return false
    const ident = decodeURIComponent(m[1]), own = ident.toUpperCase() === d.identifier.toUpperCase() || ident === String(d.id)
    const n = own ? d.shared_notes.find(x => String(x.id) === m[2]) : null
    openDock({ kind: 'shared', url: sharedNoteURL(own ? d.identifier : ident, Number(m[2])), title: n?.title || label || 'Shared note', id: m[2] })
    return true
  }, [d, openDock, mobile])
  useLive(load, ['issue', 'comment', 'timer'], d ? [d.team_id] : undefined)
  // Opened by an alias (moved issue) or by id: show the current identifier.
  useEffect(() => { if (d && ref.toUpperCase() !== d.identifier.toUpperCase()) navigate(`/issue/${d.identifier}`, { replace: true }) }, [d?.identifier]) // eslint-disable-line react-hooks/exhaustive-deps

  const merge = useCallback((fresh: Issue) => setD(cur => (cur && cur.id === fresh.id ? { ...cur, ...fresh } : cur)), [])
  const patchUndo = useIssuePatch(fresh => { merge(fresh); load() })
  const [pick, setPick] = useState<{ prop: SideProp; at: Anchor } | null>(null)
  const activity = useRef<ActivityHandle>(null)
  const relAdd = useRef<((a: Anchor) => void) | null>(null)
  const contactAdd = useRef<((a: Anchor) => void) | null>(null)
  const [dropping, setDropping] = useState(false)
  const [schedule, setSchedule] = useState(false)
  const [menu, setMenu] = useState<Anchor | null>(null)
  const [copyMenu, setCopyMenu] = useState<Anchor | null>(null)
  const [moveTeam, setMoveTeam] = useState<Anchor | null>(null)
  const [epicAsk, setEpicAsk] = useState(false)
  const [stepsAsked, setStepsAsked] = useState(false) // "Add test steps" from the menu: the empty section shows
  useEffect(() => setStepsAsked(false), [ref])
  const uploader = useUploader(d || ({ id: 0, team_id: 0 } as IssueDetail), load)

  const canEdit = !!d && app.canEdit(d.team_id) && !d.deleted_at
  const openProp = (prop: SideProp, el?: Element | null) => {
    if (!canEdit) return
    const target = el || document.querySelector(`[data-prop="${prop}"]:not([hidden])`)
    const r = target && (target as HTMLElement).offsetParent ? rectOf(target) : { x: window.innerWidth / 2 - 130, y: 120, w: 0, h: 0 }
    setPick({ prop, at: r })
  }
  const copy = async (text: string, what: string) => { await copyText(text); toast(`Copied ${what}`) }
  const copyForAI = async () => { if (!d) return; const ok = await copyIssueForAI(d, app); toast(ok ? `Copied ${d.identifier} for AI — paste it into Claude` : 'Could not copy', ok ? 'ok' : 'err') }

  // keyboard: S/A/P/L/D/E pickers, M comment, ⌘. copy ID, ⇧⌘. copy for AI, Esc back
  useEffect(() => {
    const h = (e: KeyboardEvent) => {
      if (!d) return
      if ((e.metaKey || e.ctrlKey) && (e.key === '.' || e.key === '>' || e.code === 'Period')) { e.preventDefault(); if (e.shiftKey) copyForAI(); else copy(d.identifier, d.identifier); return }
      if (e.metaKey || e.ctrlKey || e.altKey || keysBusy(e)) return
      const map: Record<string, SideProp> = { s: 'state', a: 'assignee', p: 'priority', l: 'labels', d: 'due', e: 'estimate' }
      const k = e.key.toLowerCase()
      if (map[k] && fieldOn(d.team, map[k])) { e.preventDefault(); openProp(map[k]); return }
      if (k === 'm') { e.preventDefault(); activity.current?.focusComposer(); return }
      if (k === 'n' && d.sticky !== undefined && !d.deleted_at) { e.preventDefault(); setNoteEdit(true); return }
      if (e.key === 'Escape') { e.preventDefault(); if (window.history.length > 1) navigate(-1); else navigate(`/team/${d.team.key}/issues`) }
    }
    window.addEventListener('keydown', h)
    return () => window.removeEventListener('keydown', h)
  })

  if (err) return <div className="page"><Empty title={err.status === 404 ? 'Issue not found' : 'Could not load the issue'} icon="search">{err.status === 404 ? 'It may have been deleted, or it belongs to a team you are not in.' : err.msg}</Empty></div>
  if (!d) {
    const known = knownIssue(ref), tab = tabOf(ref)
    return known ? <IssueHeader issue={known} /> : tab ? <IssueHeader issue={{ identifier: tab.ref, title: tab.title, state_type: tab.type }} /> : <Loading />
  }

  const team = d.team || app.team(d.team_id)
  const state = app.state(d.state_id)
  const fav = app.boot?.favorites.find(f => f.kind === 'issue' && f.ref_id === d.id)
  const toggleFav = async () => {
    try { if (fav) await api.del(`${V1}/favorites/${fav.id}`); else await api.post(`${V1}/favorites`, { kind: 'issue', ref_id: d.id }); await app.reload(); toast(fav ? 'Removed from favorites' : 'Added to favorites') } catch (e) { toast((e as Error).message, 'err') }
  }
  const toggleSub = async () => {
    try { await api.put(`${V1}/issues/${d.id}/subscription`, { on: !d.subscribed }); setD({ ...d, subscribed: !d.subscribed }); toast(d.subscribed ? 'You will not be notified about this issue' : 'You will be notified about changes') } catch (e) { toast((e as Error).message, 'err') }
  }
  const del = async () => {
    try {
      await api.del(`${V1}/issues/${d.id}`)
      emitChange({ kind: 'issue', team_ids: [d.team_id], ids: [d.id] })
      load()
      toast(`${d.identifier} moved to the trash`, 'ok', { label: 'Undo', run: restore })
    } catch (e) { toast((e as Error).message, 'err') }
  }
  const restore = async () => { await api.post(`${V1}/issues/${d.id}/restore`); emitChange({ kind: 'issue', team_ids: [d.team_id], ids: [d.id] }); load() }
  // Make it an epic (its sub-issues of the team become the epic's issues) or
  // turn it back into an issue (its issues become sub-issues again).
  const setEpic = async (on: boolean, f?: EpicDraft) => {
    try {
      const fresh = await patchIssue(d.id, on && f
        ? { is_epic: true, project_id: f.project_id || 0, assignee_id: f.assignee_id || 0, ...planBody(f) }
        : { is_epic: on })
      setEpicAsk(false)
      merge(fresh); load(); app.reload().catch(() => {})
      emitChange({ kind: 'issue', team_ids: [d.team_id] })
      toast(on ? `${d.identifier} is an epic now` : `${d.identifier} is an issue again`)
    } catch (e) { setEpicAsk(on); toast((e as Error).message, 'err') }
  }
  // making an epic always asks: every epic has a project, a lead, Done when and two dates (ATH-976)
  const askEpic = () => { if (!d.is_epic || d.epic_issues.length > 0) setEpicAsk(true); else setEpic(false) }
  const archive = async (on: boolean) => { const fresh = await patchUndo(d, { archived: on }, false); if (fresh) toast(on ? 'Archived' : 'Unarchived') }
  const addTask = async (when: string) => {
    try { await api.post(`${V1}/issues/${d.id}/task`, { when }); toast('Added to your Pocket Tasks'); load() } catch (e) { toast((e as Error).message, 'err') }
  }
  const md = `[${d.identifier} ${d.title}](${d.url})`
  const copyItems: MenuItem[] = [
    { label: 'Copy ID', icon: 'hash', hint: '⌘.', onSelect: () => copy(d.identifier, d.identifier) },
    { label: 'Copy link', icon: 'link', onSelect: () => copy(d.url, 'the link') },
    { label: 'Copy as Markdown link', icon: 'file-text', onSelect: () => copy(md, 'as Markdown') },
    { label: 'Copy git branch name', icon: 'git-branch', onSelect: () => copy(d.branch_name, d.branch_name) },
    'sep',
    { label: 'Copy for AI', icon: 'sparkles', hint: '⇧⌘.', onSelect: copyForAI },
  ]
  const menuItems: MenuItem[] = [
    { label: fav ? 'Remove from favorites' : 'Add to favorites', icon: 'star', onSelect: toggleFav },
    { label: d.subscribed ? 'Unsubscribe' : 'Subscribe', icon: 'bell', onSelect: toggleSub },
    ...(canEdit ? ['sep' as const,
      { label: 'Add a relation…', icon: 'link', onSelect: () => relAdd.current?.(menu!) },
      { label: 'Add a contact…', icon: 'users', onSelect: () => contactAdd.current?.(menu!) },
      { label: d.is_epic ? 'Turn back into an issue' : 'Make it an epic', icon: 'epic', onSelect: askEpic },
      ...(d.test_steps === null && !d.is_epic && !app.team(d.team_id)?.releases_on ? [{ label: 'Add test steps', icon: 'checklist', onSelect: () => { setStepsAsked(true); requestAnimationFrame(() => document.getElementById('how-to-test')?.scrollIntoView({ block: 'center' })) } }] : []),
      { label: 'Move to another team…', icon: 'move', onSelect: () => setMoveTeam(menu) },
      { label: d.archived_at ? 'Unarchive' : 'Archive', icon: 'archive', onSelect: () => archive(!d.archived_at) },
      'sep' as const,
      { label: 'Delete', icon: 'trash', danger: true, onSelect: del }] : []),
  ]

  return (
    <CodePanelContext.Provider value={codePanel}><MarkdownLinks.Provider value={openLink}>
    <div className="ip-wrap"
      onDragOver={e => { if (canEdit && e.dataTransfer.types.includes('Files')) { e.preventDefault(); setDropping(true) } }}
      onDragLeave={e => { if (e.currentTarget === e.target || !(e.currentTarget as HTMLElement).contains(e.relatedTarget as Node)) setDropping(false) }}
      onDrop={e => { if (!canEdit) return; const files = [...e.dataTransfer.files]; if (files.length && !(e.target as HTMLElement).closest('textarea')) { e.preventDefault(); uploader.send(files) } setDropping(false) }}>
      {dropping && <div className="ip-dropping">Drop to attach to {d.identifier}</div>}
      <div className="ip-main">
        {d.deleted_at && <div className="trash-banner"><Icon name="trash" size={15} />This issue is in the trash and will be deleted 30 days after it was moved there.<span className="spacer" style={{ flex: 1 }} /><button type="button" className="btn sm" onClick={() => restore().catch(e => toast((e as Error).message, 'err'))}>Restore</button></div>}
        {!d.deleted_at && d.archived_at && <div className="archived-banner"><Icon name="archive" size={15} />Archived {ago(d.archived_at)}.<span style={{ flex: 1 }} />{canEdit && <button type="button" className="btn sm" onClick={() => archive(false)}>Unarchive</button>}</div>}
        <div className="ip-inner" data-pocket-ask>
          <div className="ip-crumbs">
            <Link to={`/team/${team.key}/issues`}><TeamMark team={team} size={16} />{team.name}</Link>
            {d.epic && <><Icon name="chevron-right" size={13} className="faint" /><Link to={`/issue/${d.epic.identifier}`} title={`Epic: ${d.epic.title}`}><Icon name="epic" size={13} className="epic-mark" /><span className="ident">{d.epic.identifier}</span><span className="ellipsis hide-mobile" style={{ maxWidth: 240 }}>{d.epic.title}</span></Link></>}
            {d.parent && <><Icon name="chevron-right" size={13} className="faint" /><Link to={`/issue/${d.parent.identifier}`} title={d.parent.title}><StatusIcon state={app.state(d.parent.state_id)} size={13} /><span className="ident">{d.parent.identifier}</span><span className="ellipsis hide-mobile" style={{ maxWidth: 240 }}>{d.parent.title}</span></Link></>}
            <Icon name="chevron-right" size={13} className="faint" /><span className="ident" title={d.identifier !== `${team.key}-${d.number}` ? `Also ${team.key}-${d.number}: the number is ${team.name}’s, the letters are its epic’s or project’s` : undefined}>{d.identifier}</span>
            {d.is_epic && <EpicBadge issue={d} />}
            <span className="spacer" style={{ flex: 1 }} />
            {!d.deleted_at && <CodeButton issue={d} code={code} onStarted={() => { load(); code.reload() }} breakdown={canEdit ? () => breakdownRef.current?.() : undefined} />}
            {d.sticky !== undefined && !d.deleted_at && <button type="button" className={`btn ghost icon-only sm ${d.sticky ? 'on' : ''}`} onClick={() => setNoteEdit(true)} aria-label={d.sticky ? 'Edit your sticky note' : 'Add a sticky note'} title={`${d.sticky ? 'Edit your sticky note' : 'Sticky note: where this stands, only you see it'} (N)`}><Icon name="pin" size={15} /></button>}
            <button type="button" className={`btn ghost icon-only sm star-btn ${fav ? 'on' : ''}`} onClick={toggleFav} aria-label={fav ? 'Remove from favorites' : 'Add to favorites'} title="Favorite"><Icon name="star" size={15} fill={!!fav} /></button>
            <button type="button" className="btn ghost icon-only sm" onClick={e => setCopyMenu(rectOf(e.currentTarget))} aria-label="Copy" aria-haspopup="menu" title="Copy: ID, link, Markdown, for AI"><Icon name="copy" size={15} /></button>
            <button type="button" className="btn ghost icon-only sm" onClick={e => setMenu(rectOf(e.currentTarget))} aria-label="Issue menu" title="More"><Icon name="more" size={16} /></button>
          </div>
          {d.sticky !== undefined && !d.deleted_at && <StickyNote issue={d} editing={noteEdit} setEditing={setNoteEdit} onSaved={st => setD(cur => cur && cur.id === d.id ? { ...cur, sticky: st } : cur)} />}
          <TitleEditor issue={d} canEdit={canEdit} onSave={async t => { const f = await patchIssue(d.id, { title: t }).catch(e => { toast((e as Error).message, 'err'); return null }); if (f) { merge(f); emitChange({ kind: 'issue', team_ids: [d.team_id], ids: [d.id] }) } }} />
          {mobile && <MobileChips issue={d} onOpen={openProp} canEdit={canEdit} />}
          <Description issue={d} canEdit={canEdit} onSaved={merge} />
          {d.test_steps !== undefined && !d.deleted_at && <TestStepsSection issue={d} steps={d.test_steps} canEdit={canEdit} offer={stepsAsked || (!!app.team(d.team_id)?.releases_on && !d.is_epic)}
            onChanged={st => setD(cur => cur && cur.id === d.id ? { ...cur, test_steps: st } : cur)} />}
          {!d.deleted_at && <SharedNotes issue={d} canEdit={canEdit} openId={sharedOpen} onOpen={openShared} />}
          {!d.deleted_at && <div className="ip-private">
            <div className="ip-private-label"><Icon name="lock" size={12} />Only you<span className="faint">· nobody else on the team sees your conversations and notes</span></div>
            <CodeConversations issue={d} code={code} openUrls={docks.filter(t => t.kind === 'ai').map(t => t.url)} />
            <IssueNotes issue={d} openId={noteOpen} onOpen={n => openDock({ kind: 'note', url: n.url, title: n.title, id: n.id })} onUnlinked={id => { const t = docksRef.current.find(x => x.kind === 'note' && x.id === id); if (t) closeDock(t.key) }}
              canShare={canEdit} onShared={n => openShared(n)} />
          </div>}
          <IssueDeploy issue={d} deploy={deploy} onFixStarted={code.reload} />
          {d.is_epic && d.epic_plan && !d.deleted_at && <EpicPlanSection plan={d.epic_plan} today={app.boot?.today || ''} onChanged={p => setD(cur => cur && cur.id === d.id ? { ...cur, epic_plan: p } : cur)} />}
          {d.is_epic && <EpicIssues issue={d} canEdit={canEdit} onChanged={load} />}
          <SubIssues issue={d} canEdit={canEdit} onChanged={load} breakdownRef={breakdownRef} />
          <Relations issue={d} canEdit={canEdit} onChanged={load} addRef={relAdd} />
          <Attachments issue={d} canEdit={canEdit} onChanged={load} uploader={uploader} />
          <Contacts issue={d} canEdit={canEdit} onChanged={load} addRef={contactAdd} />
          {mobile && <div className="ip-sec"><SideExtras issue={d} code={code} canEdit={canEdit} onChanged={load} onSchedule={() => setSchedule(true)} onTask={addTask} copy={copy} copyForAI={copyForAI} /></div>}
          <IssueActivity ref={activity} issue={d} onChanged={load} canEdit={canEdit} />
        </div>
      </div>
      {docks.length > 0 && <IssueDock issue={d} code={code} tabs={docks} active={activeDock} mobile={mobile}
        onOpen={(url, title) => { openDock({ kind: 'ai', url, title: `${d.identifier} · ${title.replace(/^Fork of .*/, 'Fork')}` }); code.reload() }}
        onRename={(key, title) => setDocks(list => list.map(t => t.key === key ? { ...t, title } : t))}
        onActivate={setActiveDock} onCloseTab={closeDock} onCloseAll={() => { setDocks([]); setActiveDock('') }} onStarted={() => { load(); code.reload() }}
        onMoved={(key, tid, status) => {
          code.patch(tid, status); setDockVersion(v => v + 1)
          // a draft became a conversation: the tab now stands for the conversation, not the draft
          if (tid) setDocks(list => list.map(t => t.key === key ? { ...t, url: `${new URL(t.url, location.href).origin}/t/${tid}`, send: false } : t))
        }} />}
      {!mobile && !docks.length && <aside className="ip-side" aria-label="Properties">
        <Properties issue={d} canEdit={canEdit} onOpen={openProp} />
        <div className="ip-side-sec ip-side-actions">
          <button type="button" className={`side-btn ${d.subscribed ? 'on' : ''}`} onClick={toggleSub}><Icon name="bell" size={15} />{d.subscribed ? 'Subscribed' : 'Subscribe'}<span className="hint">{d.subscriber_ids.length} following</span></button>
          {canEdit && <button type="button" className="side-btn" onClick={e => relAdd.current?.(rectOf(e.currentTarget))}><Icon name="link" size={15} />Add a relation</button>}
          {canEdit && <button type="button" className="side-btn" onClick={e => contactAdd.current?.(rectOf(e.currentTarget))}><Icon name="users" size={15} />Add a contact</button>}
        </div>
        <SideExtras issue={d} code={code} canEdit={canEdit} onChanged={load} onSchedule={() => setSchedule(true)} onTask={addTask} copy={copy} copyForAI={copyForAI} />
      </aside>}
      {pick && pick.prop !== 'parent' && <PropertyPicker prop={pick.prop} issue={d} anchor={pick.at} onClose={() => setPick(null)} onPatch={p => patchUndo(d, p)} />}
      {pick?.prop === 'parent' && <IssueSearchPicker anchor={pick.at} title="Parent issue" exclude={[d.id, ...d.sub_issues.map(s => s.id)]} teamId={d.team_id} onClose={() => setPick(null)} onPick={p => patchUndo(d, { parent_id: p.id })} />}
      {menu && <Menu anchor={menu} items={menuItems} width={240} align="right" onClose={() => setMenu(null)} />}
      {copyMenu && <Menu anchor={copyMenu} items={copyItems} width={240} align="right" onClose={() => setCopyMenu(null)} />}
      {moveTeam && <TeamMove issue={d} anchor={moveTeam} onClose={() => setMoveTeam(null)} onMoved={fresh => { toast(`Moved to ${app.team(fresh.team_id)?.name} as ${fresh.identifier}`); navigate(`/issue/${fresh.identifier}`, { replace: true }) }} />}
      {epicAsk && !d.is_epic && <MakeEpicDialog issue={d} onClose={() => setEpicAsk(false)} onMake={f => setEpic(true, f)} />}
      {epicAsk && d.is_epic && <Confirm danger={false} title={d.is_epic ? `Turn ${d.identifier} back into an issue?` : `Make ${d.identifier} an epic?`}
        confirmLabel={d.is_epic ? 'Turn into an issue' : 'Make it an epic'} onCancel={() => setEpicAsk(false)} onConfirm={() => setEpic(!d.is_epic)}
        message={d.is_epic
          ? <>Its {d.epic_issues.length} issue{d.epic_issues.length === 1 ? '' : 's'} leave the epic. Those without a parent become its sub-issues.</>
          : <>An epic holds the issues of one bigger piece of work.{d.sub_issues.length > 0 && <> Its {d.sub_issues.length} sub-issue{d.sub_issues.length === 1 ? '' : 's'} become the epic’s issues.</>}{(d.parent || d.epic) && <> It stops being {d.parent ? `a sub-issue of ${d.parent.identifier}` : `part of ${d.epic!.identifier}`}: epics stand on their own.</>}</>} />}
      {schedule && <ScheduleDialog issue={d} onClose={() => setSchedule(false)} onDone={() => { setSchedule(false); load() }} />}
    </div>
    </MarkdownLinks.Provider></CodePanelContext.Provider>
  )
}

/** What's known of an issue before it loads (its row in a list, a
 *  notification, its tab): the header and the main properties, laid out as
 *  the page will be, instead of a bare "Loading…". */
type KnownIssue = Pick<IssueRef, 'identifier' | 'title'> & Partial<Pick<IssueRef, 'team_id' | 'state_id' | 'priority'>> & { state_type?: StateType; label_ids?: number[]; assignee_id?: number | null }
function IssueHeader({ issue }: { issue: KnownIssue }) {
  const app = useApp()
  const progress = useStateProgress()
  const team = app.team(issue.team_id) || app.teamByKey(issue.identifier.split('-')[0])
  const state = app.state(issue.state_id)
  const assignee = app.person(issue.assignee_id)
  const labels = (issue.label_ids || []).flatMap(id => { const l = app.label(id); return l ? [l] : [] })
  const status = <><StatusIcon state={state} type={issue.state_type} progress={progress(state)} />{state?.name || (issue.state_type && STATE_TYPE_LABEL[issue.state_type])}</>
  const prio = issue.priority !== undefined && <><PriorityIcon priority={issue.priority} />{priorityLabel(issue.priority)}</>
  const who = 'assignee_id' in issue && <><PersonAvatar person={assignee} size={20} />{assignee ? personName(assignee) : 'Unassigned'}</>
  const pills = labels.map(l => <LabelPill key={l.id} name={l.name} color={l.color} />)
  return (
    <div className="ip-wrap">
      <div className="ip-main"><div className="ip-inner">
        <div className="ip-crumbs">
          {team && <><Link to={`/team/${team.key}/issues`}><TeamMark team={team} size={16} />{team.name}</Link><Icon name="chevron-right" size={13} className="faint" /></>}
          <span className="ident">{issue.identifier}</span>
        </div>
        <h1 className="ip-title">{issue.title}</h1>
        <div className="ip-chips">
          {(state || issue.state_type) && <span className="chip">{status}</span>}
          {!!issue.priority && <span className="chip">{prio}</span>}
          {pills.length > 0 && <span className="chip">{pills}</span>}
        </div>
        <Loading />
      </div></div>
      <aside className="ip-side" aria-label="Properties"><div className="ip-props">
        {(state || issue.state_type) && <div className="ip-prop"><span className="lbl">Status</span><span className="ip-val">{status}</span></div>}
        {prio && <div className="ip-prop"><span className="lbl">Priority</span><span className={`ip-val ${issue.priority ? '' : 'is-empty'}`}>{prio}</span></div>}
        {who && <div className="ip-prop"><span className="lbl">Assignee</span><span className={`ip-val ${assignee ? '' : 'is-empty'}`}>{who}</span></div>}
        {pills.length > 0 && <div className="ip-prop"><span className="lbl">Labels</span><span className="ip-val labels">{pills}</span></div>}
      </div></aside>
    </div>
  )
}

function TeamMove({ issue, anchor, onClose, onMoved }: { issue: IssueDetail; anchor: Anchor; onClose: () => void; onMoved: (i: Issue) => void }) {
  const items = useItems()
  const { toast } = useToast()
  return <PickerMenu anchor={anchor} items={items.teams().filter(t => t.value !== issue.team_id)} placeholder="Move to team…" onClose={onClose}
    onPick={async v => { try { const f = await patchIssue(issue.id, { team_id: v }); emitChange({ kind: 'issue', team_ids: [issue.team_id, v], ids: [issue.id] }); onMoved(f) } catch (e) { toast((e as Error).message, 'err') } }} />
}

// ---------- title + description ----------

function TitleEditor({ issue, canEdit, onSave }: { issue: IssueDetail; canEdit: boolean; onSave: (t: string) => void }) {
  const [v, setV] = useState(issue.title)
  const ref = useRef<HTMLTextAreaElement>(null)
  const focused = useRef(false)
  useEffect(() => { if (!focused.current) setV(issue.title) }, [issue.title])
  useLayoutEffect(() => { const el = ref.current; if (el) { el.style.height = 'auto'; el.style.height = el.scrollHeight + 'px' } }, [v])
  const commit = () => { const t = v.replace(/\s+/g, ' ').trim(); if (!t) { setV(issue.title); return } if (t !== issue.title) onSave(t) }
  return <textarea ref={ref} className="ip-title" rows={1} value={v} readOnly={!canEdit} aria-label="Title" spellCheck
    onFocus={() => { focused.current = true }} onChange={e => setV(e.target.value.replace(/\n/g, ''))}
    onBlur={() => { focused.current = false; commit() }}
    onKeyDown={e => { if (e.key === 'Enter') { e.preventDefault(); (e.target as HTMLTextAreaElement).blur() } if (e.key === 'Escape') { e.stopPropagation(); setV(issue.title); requestAnimationFrame(() => ref.current?.blur()) } }} />
}

function Description({ issue, canEdit, onSaved }: { issue: IssueDetail; canEdit: boolean; onSaved: (i: Issue) => void }) {
  const { toast } = useToast()
  const [editing, setEditing] = useState(false)
  const [draft, setDraft] = useState(issue.description || '')
  const saved = useRef(issue.description || '')
  const [state, setState] = useState<'' | 'saving' | 'saved'>('')
  useEffect(() => { if (!editing) { setDraft(issue.description || ''); saved.current = issue.description || '' } }, [issue.description, editing])
  const save = useCallback(async (text: string) => {
    if (text === saved.current) return
    setState('saving')
    try {
      const f = await patchIssue(issue.id, { description: text })
      saved.current = text
      onSaved(f)
      setState('saved')
      emitChange({ kind: 'issue', team_ids: [issue.team_id], ids: [issue.id] })
    } catch (e) { toast((e as Error).message, 'err'); setState('') }
  }, [issue.id, issue.team_id, onSaved, toast])
  useEffect(() => {
    if (!editing) return
    const t = window.setTimeout(() => save(draft), 900)
    return () => window.clearTimeout(t)
  }, [draft, editing, save])
  if (editing) return (
    <div className="ip-desc">
      <MarkdownEditor value={draft} onChange={setDraft} autoFocus minRows={4} teamId={issue.team_id} issueRef={issue.id} issueIdent={issue.identifier} placeholder="Add a description… (Markdown, @ to mention, [[ for a shared note, paste images)"
        onBlur={() => { save(draft); setEditing(false) }} onSubmit={() => { save(draft); setEditing(false) }} preview={false} bare />
      <div className="faint xsmall">{state === 'saving' ? 'Saving…' : state === 'saved' ? 'Saved' : 'Saves as you type · ⌘↵ to finish'}</div>
    </div>
  )
  const text = issue.description || ''
  return (
    <div className="ip-desc" onClick={e => { if (canEdit && !(e.target as HTMLElement).closest('a, input, button')) setEditing(true) }}>
      {text.trim() ? <Markdown text={text} onToggle={canEdit ? line => { const n = toggleCheckbox(text, line); setDraft(n); save(n) } : undefined} />
        : <div className="ip-desc-empty">{canEdit ? 'Add a description…' : 'No description.'}</div>}
    </div>
  )
}

// ---------- properties ----------

function usePropValues(issue: IssueDetail) {
  const app = useApp()
  const progress = useStateProgress()
  const state = app.state(issue.state_id)
  const project = app.project(issue.project_id)
  const cycle = app.cycle(issue.cycle_id)
  const ms = app.milestone(issue.milestone_id)
  const assignee = app.person(issue.assignee_id)
  const team = issue.team || app.team(issue.team_id)
  return { app, state, project, cycle, ms, assignee, team, progress }
}

function Properties({ issue, canEdit, onOpen }: { issue: IssueDetail; canEdit: boolean; onOpen: (p: SideProp, el?: Element) => void }) {
  const { app, state, project, cycle, ms, assignee, team, progress } = usePropValues(issue)
  // an epic's own ticket letters ("CH": its issues read CH-12, not WEB-12)
  const [lettersOpen, setLettersOpen] = useState(false)
  const ownTeam = app.team(issue.team_id)
  const hasLetters = issue.is_epic && !!ownTeam?.letters && ownTeam.key === team?.key
  // open = a link to what the row points at (the epic, the parent), shown
  // beside the value so the picker stays one click and opening is another.
  const row = (p: SideProp, label: string, value: React.ReactNode, empty = false, cls = '', open?: { to: string; title: string }) => (
    <div className={`ip-prop ${open ? 'has-open' : ''}`}><span className="lbl">{label}</span>
      <button type="button" className={`ip-val ${empty ? 'is-empty' : ''} ${cls}`} data-prop={p} disabled={!canEdit} onClick={e => onOpen(p, e.currentTarget)}>{value}</button>
      {open && <Link to={open.to} className="ip-open" title={open.title} aria-label={open.title}><Icon name="arrow-up-right" size={14} /></Link>}</div>
  )
  return (
    <div className="ip-props">
      {row('state', 'Status', <><StatusIcon state={state} progress={progress(state)} />{state?.name}</>)}
      {fieldOn(team, 'priority') && row('priority', 'Priority', <><PriorityIcon priority={issue.priority} />{priorityLabel(issue.priority)}</>, !issue.priority)}
      {row('assignee', 'Assignee', <><PersonAvatar person={assignee} size={20} />{assignee ? personName(assignee) : 'Unassigned'}</>, !assignee)}
      {fieldOn(team, 'labels') && row('labels', 'Labels', issue.label_ids.length ? issue.label_ids.map(id => { const l = app.label(id); return l ? <LabelPill key={id} name={l.name} color={l.color} /> : null }) : <><Icon name="tag" size={14} />Add labels</>, !issue.label_ids.length, 'labels')}
      {row('project', 'Project', project ? <><ProjectMark icon={project.icon} color={project.color} size={15} /><span className="ellipsis">{project.name}</span></> : <><Icon name="briefcase" size={14} />No project</>, !project)}
      {project && fieldOn(team, 'milestone') && row('milestone', 'Milestone', ms ? <><Icon name="diamond" size={13} />{ms.name}</> : <><Icon name="diamond" size={13} />No milestone</>, !ms)}
      {fieldOn(team, 'cycle') && row('cycle', 'Cycle', cycle ? <><Icon name="cycle" size={14} />{cycle.name || `Cycle ${cycle.number}`}{cycle.status === 'current' && <span className="faint xsmall">current</span>}</> : <><Icon name="cycle" size={14} />No cycle</>, !cycle)}
      {team && fieldOn(team, 'estimate') && row('estimate', 'Estimate', <><Icon name="triangle" size={13} />{issue.estimate !== null ? estimateLabel(team.estimate_scale, issue.estimate) + (team.estimate_scale !== 'tshirt' ? ' points' : '') : 'No estimate'}</>, issue.estimate === null)}
      {fieldOn(team, 'due') && row('due', 'Due date', issue.due_date ? <DueChip due={issue.due_date} done={isDone(issue.state_type)} /> : <><Icon name="calendar" size={14} />No due date</>, !issue.due_date)}
      {!issue.is_epic && (issue.epic || app.epics.some(e => e.team_id === issue.team_id)) && row('epic', 'Epic', issue.epic ? <><Icon name="epic" size={13} className="epic-mark" /><span className="ellipsis">{issue.epic.title}</span></> : <><Icon name="epic" size={13} />No epic</>, !issue.epic, '', issue.epic ? { to: `/issue/${issue.epic.identifier}`, title: `Open epic ${issue.epic.identifier}` } : undefined)}
      {hasLetters && <div className="ip-prop"><span className="lbl">Letters</span>
        <button type="button" className={`ip-val ${issue.letters ? '' : 'is-empty'}`} disabled={!canEdit} title={issue.letters ? `Its issues read ${issue.letters}-12 instead of ${ownTeam!.key}-12` : `Short letters for this epic’s issues instead of ${ownTeam!.key}`}
          onClick={() => setLettersOpen(true)}>{issue.letters ? <span className="ui-key">{issue.letters}</span> : <><Icon name="tag" size={14} />Set letters</>}</button></div>}
      {lettersOpen && ownTeam && <LettersDialog team={ownTeam} epic={{ id: issue.id, title: issue.title }} onClose={() => setLettersOpen(false)} />}
      {!issue.is_epic && row('parent', 'Parent', issue.parent ? <><StatusIcon state={app.state(issue.parent.state_id)} size={13} /><span className="ellipsis">{issue.parent.identifier} {issue.parent.title}</span></> : <><Icon name="subtasks" size={14} />No parent</>, !issue.parent, '', issue.parent ? { to: `/issue/${issue.parent.identifier}`, title: `Open ${issue.parent.identifier}` } : undefined)}
    </div>
  )
}

function MobileChips({ issue, canEdit, onOpen }: { issue: IssueDetail; canEdit: boolean; onOpen: (p: SideProp, el?: Element) => void }) {
  const { app, state, project, cycle, assignee, team, progress } = usePropValues(issue)
  const chip = (p: SideProp, content: React.ReactNode, empty = false) => <button type="button" className={`chip ${empty ? 'is-empty' : ''}`} data-prop={p} disabled={!canEdit} onClick={e => onOpen(p, e.currentTarget)}>{content}</button>
  return (
    <div className="ip-chips">
      {chip('state', <><StatusIcon state={state} progress={progress(state)} />{state?.name}</>)}
      {fieldOn(team, 'priority') && chip('priority', <><PriorityIcon priority={issue.priority} />{issue.priority ? priorityLabel(issue.priority) : 'Priority'}</>, !issue.priority)}
      {chip('assignee', <><PersonAvatar person={assignee} size={16} />{assignee ? personName(assignee) : 'Assignee'}</>, !assignee)}
      {fieldOn(team, 'labels') && chip('labels', issue.label_ids.length ? issue.label_ids.map(id => { const l = app.label(id); return l ? <LabelPill key={id} name={l.name} color={l.color} /> : null }) : <><Icon name="tag" size={13} />Labels</>, !issue.label_ids.length)}
      {chip('project', project ? <><ProjectMark icon={project.icon} color={project.color} size={13} />{project.name}</> : <><Icon name="briefcase" size={13} />Project</>, !project)}
      {fieldOn(team, 'cycle') && chip('cycle', <><Icon name="cycle" size={13} />{cycle ? cycle.name || `Cycle ${cycle.number}` : 'Cycle'}</>, !cycle)}
      {team && fieldOn(team, 'estimate') && chip('estimate', <><Icon name="triangle" size={12} />{issue.estimate !== null ? estimateLabel(team.estimate_scale, issue.estimate) : 'Estimate'}</>, issue.estimate === null)}
      {fieldOn(team, 'due') && chip('due', <><Icon name="calendar" size={13} />{issue.due_date ? shortDate(issue.due_date) : 'Due date'}</>, !issue.due_date)}
      {!issue.is_epic && (issue.epic || app.epics.some(e => e.team_id === issue.team_id)) && chip('epic', <><Icon name="epic" size={13} className={issue.epic ? 'epic-mark' : ''} />{issue.epic ? issue.epic.title : 'Epic'}</>, !issue.epic)}
    </div>
  )
}

// ---------- time, integrations, copy ----------

function SideExtras({ issue, code, canEdit, onChanged, onSchedule, onTask, copy, copyForAI }: { issue: IssueDetail; code: IssueCode; canEdit: boolean; onChanged: () => void; onSchedule: () => void; onTask: (when: string) => void; copy: (t: string, w: string) => void; copyForAI: () => void }) {
  const app = useApp()
  const { toast } = useToast()
  const [dur, setDur] = useState('')
  const [entries, setEntries] = useState<TimeEntry[]>([])
  const [taskMenu, setTaskMenu] = useState<Anchor | null>(null)
  const timer = useTimer()
  const cur = currentOf(timer)
  const running = !!cur && cur.issue?.id === issue.id
  // Pocket Time's timer for something else (another issue, another app)
  const other = timer?.shared && cur && !running ? cur : null
  const control = useTimerControl()
  const now = useTick(!!cur)
  useEffect(() => { api.get<{ entries: TimeEntry[] }>(`${V1}/issues/${issue.id}/time`).then(r => setEntries(r.entries || [])).catch(() => {}) }, [issue.id, issue.time_minutes])
  const log = async () => {
    const m = parseMinutes(dur)
    if (!m) { toast('Write the time like 1h30m, 45m or 90', 'err'); return }
    try { await api.post(`${V1}/issues/${issue.id}/time`, { duration: dur }); setDur(''); toast(`Logged ${fmtMinutes(m)}`); onChanged() } catch (e) { toast((e as Error).message, 'err') }
  }
  const startStop = async () => {
    if (running) await control.stop(cur)
    else await control.start(issue)
    app.reload().catch(() => {}); onChanged()
  }
  const elapsed = running && cur ? Math.round(elapsedSecs(cur, now) / 60) : 0
  const mine = entries.filter(e => !e.started_at).slice(0, 3)
  const team = app.team(issue.team_id)
  return (
    <>
      {team?.releases_on && <ReleaseBox issue={issue} canEdit={canEdit} />}
      <div className="ip-side-sec">
        <h4><Icon name="timer" size={13} />Time</h4>
        <div className="row"><span className="time-total">{fmtMinutes(issue.time_minutes) || '0 min'}</span><span className="spacer" />
          {canEdit && <button type="button" className={`btn sm ${running ? 'danger' : ''}`} onClick={startStop} disabled={control.busy}
            title={timer?.shared ? 'The same timer as in Pocket Time' : undefined}><Icon name={running ? 'stop' : 'play'} size={13} />{running ? 'Stop' : 'Start timer'}</button>}</div>
        {running && <div className="timer-run"><span className="rec-dot" />Running · {fmtMinutes(elapsed) || 'just started'}{timer?.shared && <span className="muted xsmall" style={{ fontWeight: 400 }}>· in Pocket Time too</span>}</div>}
        {other && <div className="xsmall muted timer-other">
          <span className="rec-dot" />
          <span className="grow ellipsis" title={other.startedIn ? `Started in ${other.startedIn}` : undefined}>Timer running in Pocket Time: {other.issue && !other.elsewhere ? <Link to={`/issue/${other.issue.identifier}`}>{other.name}</Link> : other.name}{other.startedIn && !['Pocket Time', 'Pocket Projects'].includes(other.startedIn) ? ` (${other.startedIn})` : ''} · {fmtMinutes(Math.round(elapsedSecs(other, now) / 60)) || 'just started'}</span>
          <button type="button" className="link-btn xsmall" onClick={() => control.stop(other)} disabled={control.busy}>Stop</button>
        </div>}
        {timer?.shared && timer.time_error && <div className="xsmall danger-text">{timer.time_error}</div>}
        {control.dialog}
        {canEdit && <form className="time-form" onSubmit={e => { e.preventDefault(); log() }}>
          <input value={dur} onChange={e => setDur(e.target.value)} placeholder="Log time, e.g. 1h30m" aria-label="Time to log" />
          <button type="submit" className="btn sm" disabled={!dur.trim()}>Log</button>
        </form>}
        {mine.length > 0 && <div className="xsmall muted" style={{ marginTop: 6, display: 'grid', gap: 2 }}>
          {mine.map(e => <span key={e.id}>{personName(app.person(e.user_id))} · {fmtMinutes(e.minutes)} · {shortDate(e.spent_on)}{e.note ? ` · ${e.note}` : ''}</span>)}
        </div>}
      </div>
      <div className="ip-side-sec ip-side-actions">
        <h4><Icon name="grid" size={13} />Pocket apps</h4>
        <button type="button" className="side-btn" onClick={e => setTaskMenu(rectOf(e.currentTarget))}><Icon name="check-circle" size={15} />Add to my Tasks</button>
        <button type="button" className="side-btn" onClick={onSchedule}><Icon name="calendar-plus" size={15} />Schedule…</button>
      </div>
      {!issue.deleted_at && <CodeSide issue={issue} code={code} onStarted={() => { onChanged(); code.reload() }} />}
      <div className="ip-side-sec ip-side-actions">
        <h4><Icon name="copy" size={13} />Copy</h4>
        <button type="button" className="side-btn" onClick={copyForAI} title="The whole issue as Markdown: paste it into Claude or another assistant"><Icon name="sparkles" size={15} />For AI<span className="hint">⇧⌘.</span></button>
        <button type="button" className="side-btn" onClick={() => copy(issue.identifier, issue.identifier)}><Icon name="hash" size={15} />ID<span className="hint">⌘.</span></button>
        <button type="button" className="side-btn" onClick={() => copy(issue.url, 'the link')}><Icon name="link" size={15} />Link</button>
        <button type="button" className="side-btn" onClick={() => copy(issue.branch_name, issue.branch_name)} title={issue.branch_name}><Icon name="git-branch" size={15} /><span className="ellipsis">Git branch</span><span className="hint ellipsis" style={{ maxWidth: 120 }}>{issue.branch_name}</span></button>
        <button type="button" className="side-btn" onClick={() => copy(`[${issue.identifier} ${issue.title}](${issue.url})`, 'as Markdown')}><Icon name="file-text" size={15} />Markdown link</button>
      </div>
      <div className="ip-side-sec xsmall faint">Created {ago(issue.created_at)} · Updated {ago(issue.updated_at)}</div>
      {taskMenu && <Menu anchor={taskMenu} width={200} onClose={() => setTaskMenu(null)} items={[
        { heading: 'Add to Pocket Tasks' },
        { label: 'For today', icon: 'star', onSelect: () => onTask('today') },
        { label: 'For tomorrow', icon: 'calendar', onSelect: () => onTask('tomorrow') },
        { label: 'No date', icon: 'inbox', onSelect: () => onTask('') },
      ]} />}
    </>
  )
}

function ScheduleDialog({ issue, onClose, onDone }: { issue: IssueDetail; onClose: () => void; onDone: () => void }) {
  const app = useApp()
  const { toast } = useToast()
  const me = app.user?.id
  const team = app.team(issue.team_id)
  const [title, setTitle] = useState(`${issue.identifier} ${issue.title}`)
  const [start, setStart] = useState(`${addDays(today(), 1)}T10:00`)
  const [dur, setDur] = useState(30)
  const [users, setUsers] = useState<number[]>(issue.assignee_id && issue.assignee_id !== me ? [issue.assignee_id] : [])
  const [emails, setEmails] = useState<string[]>([])
  const [busy, setBusy] = useState(false)
  const members = (team?.members || []).filter(m => m.id !== me)
  const contacts = issue.contacts.filter(c => c.email)
  const toggle = <T,>(list: T[], v: T) => (list.includes(v) ? list.filter(x => x !== v) : [...list, v])
  const send = async () => {
    setBusy(true)
    try {
      await api.post(`${V1}/issues/${issue.id}/event`, { title, start, duration_min: dur, user_ids: users, emails })
      toast('Added to your Pocket Calendar')
      onDone()
    } catch (e) { toast((e as Error).message, 'err') } finally { setBusy(false) }
  }
  return (
    <Modal title="Schedule in Pocket Calendar" onClose={onClose} size="sm" footer={<>
      <button type="button" className="btn" onClick={onClose}>Cancel</button>
      <button type="button" className="btn primary" disabled={busy || !start} onClick={send}>{busy ? 'Scheduling…' : 'Schedule'}</button>
    </>}>
      <div className="stack">
        <Field label="Title"><input value={title} onChange={e => setTitle(e.target.value)} /></Field>
        <div className="two-col">
          <Field label="Starts"><input type="datetime-local" value={start} onChange={e => setStart(e.target.value)} /></Field>
          <Field label="Duration" group><Select value={dur} onChange={setDur} options={[15, 30, 45, 60, 90, 120, 180].map(m => ({ value: m, label: fmtMinutes(m) }))} /></Field>
        </div>
        {(members.length > 0 || contacts.length > 0) && <Field label="Invite" group>
          <div className="stack tight">
            {members.map(m => <label key={m.id} className="row small"><input type="checkbox" checked={users.includes(m.id)} onChange={() => setUsers(toggle(users, m.id))} /><PersonAvatar person={m} size={18} />{m.name || m.email}{m.id === issue.assignee_id && <span className="faint xsmall">assignee</span>}</label>)}
            {contacts.map(c => <label key={c.id} className="row small"><input type="checkbox" checked={emails.includes(c.email)} onChange={() => setEmails(toggle(emails, c.email))} /><Icon name="user" size={14} className="muted" />{c.name} <span className="faint xsmall">{c.email}</span></label>)}
          </div>
        </Field>}
        <p className="muted xsmall" style={{ margin: 0 }}>The event links back to {issue.identifier} and shows under its attachments.</p>
      </div>
    </Modal>
  )
}
