// Sections of the issue page: sub-issues (with Pocket AI break-down),
// relations, attachments (files, links, git, calendar, tasks), the team's shared
// notes, the person's own notes and contacts.
import React, { Fragment, useEffect, useRef, useState } from 'react'
import { api, appURL, upload, V1 } from '../../lib/api'
import { emitChange, useApp } from '../../lib/app-context'
import { ago, bytes } from '../../lib/format'
import type { Attachment, ContactSuggestion, Issue, IssueDetail, RelatedSection, RelationOut, SharedNote } from '../../lib/types'
import { Icon } from '../icons'
import { IssueLink, personName, ProgressRing, StatusIcon } from '../issue-bits'
import { IssueRow } from '../IssueRow'
import { openCreateIssue } from '../CreateIssue'
import { IssueSearchPicker } from '../issues/IssueSearch'
import { NoteSearch } from '../project/Resources'
import { type Anchor, Confirm, Menu, type MenuItem, Modal, Popover, Prompt, Spinner, rectOf, useToast } from '../ui'
import { sharedNoteURL } from '../../pages/SharedNotePage'
import { FixPromptButton, PRDetailsList, PRSummary, usePRDetails } from './PRDetails'
import { SlackSend } from './SlackSend'
import { PRReviewButton, usePRReview } from './PRReview'

const changed = (is: IssueDetail) => emitChange({ kind: 'issue', team_ids: [is.team_id], ids: [is.id] })

// ---------- sub-issues ----------

export function SubIssues({ issue, canEdit, onChanged, breakdownRef }: { issue: IssueDetail; canEdit: boolean; onChanged: () => void; breakdownRef?: React.MutableRefObject<(() => void) | null> }) {
  const { toast } = useToast()
  const [title, setTitle] = useState('')
  const [adding, setAdding] = useState(false)
  const [ai, setAi] = useState<{ title: string; description: string; on: boolean }[] | null>(null)
  const [aiBusy, setAiBusy] = useState(false)
  const [creating, setCreating] = useState(false)
  const input = useRef<HTMLInputElement>(null)
  const subs = issue.sub_issues
  const done = subs.filter(s => s.state_type === 'completed' || s.state_type === 'canceled').length
  const add = async () => {
    if (!title.trim()) return
    try {
      await api.post(`${V1}/issues`, { team_id: issue.team_id, title: title.trim(), parent_id: issue.id })
      setTitle(''); changed(issue); onChanged()
      requestAnimationFrame(() => input.current?.focus())
    } catch (e) { toast((e as Error).message, 'err') }
  }
  const section = useRef<HTMLElement>(null)
  const breakdown = async () => {
    setAiBusy(true)
    section.current?.scrollIntoView({ behavior: 'smooth', block: 'nearest' })
    try {
      const r = await api.post<{ sub_issues: { title: string; description: string }[] }>(`${V1}/ai/breakdown`, { issue: issue.identifier, count: 5 })
      if (!r.sub_issues?.length) toast('Pocket AI had no suggestions')
      setAi((r.sub_issues || []).map(s => ({ ...s, on: true })))
    } catch (e) { toast((e as Error).message, 'err') } finally { setAiBusy(false) }
  }
  if (breakdownRef) breakdownRef.current = canEdit ? breakdown : null
  const createAi = async () => {
    if (!ai) return
    setCreating(true)
    let n = 0
    try {
      for (const s of ai.filter(x => x.on)) { await api.post(`${V1}/issues`, { team_id: issue.team_id, title: s.title, description: s.description, ...(asEpic ? { epic_id: issue.id } : { parent_id: issue.id }) }); n++ }
      toast(`Created ${n} ${asEpic ? 'issue' : 'sub-issue'}${n === 1 ? '' : 's'}${asEpic ? ' in the epic' : ''}`)
      setAi(null); changed(issue); onChanged()
    } catch (e) { toast((e as Error).message, 'err'); onChanged() } finally { setCreating(false) }
  }
  // An epic keeps its issues in "Issues in this epic"; here only Pocket AI's
  // break-down shows (its suggestions become the epic's issues).
  const asEpic = issue.is_epic
  const aiBlocks = <>
    {aiBusy && <div className="ai-suggest ai-thinking"><span className="code-pulse" />Pocket AI is breaking this down into {asEpic ? 'issues' : 'sub-issues'}…</div>}
    {ai && ai.length > 0 && <div className="ai-suggest">
      <div className="row small" style={{ fontWeight: 600, marginBottom: 4 }}><Icon name="sparkles" size={14} />Suggested {asEpic ? 'issues for the epic' : 'sub-issues'}</div>
      {ai.map((s, i) => <label key={i} className="ai-suggest-item"><input type="checkbox" checked={s.on} onChange={e => setAi(ai.map((x, j) => (j === i ? { ...x, on: e.target.checked } : x)))} />
        <span>{s.title}{s.description && <small>{s.description}</small>}</span></label>)}
      <div className="row" style={{ justifyContent: 'flex-end', marginTop: 6 }}>
        <button type="button" className="btn ghost sm" onClick={() => setAi(null)}>Dismiss</button>
        <button type="button" className="btn primary sm" disabled={creating || !ai.some(x => x.on)} onClick={createAi}>{creating ? 'Creating…' : `Create ${ai.filter(x => x.on).length}`}</button>
      </div>
    </div>}
  </>
  if (asEpic && !subs.length) return <section ref={section} hidden={!aiBusy && !ai?.length}>{aiBlocks}</section>
  if (!subs.length && !canEdit) return null
  return (
    <section className="ip-sec" ref={section}>
      <div className="ip-sec-head">
        <h3>Sub-issues {subs.length > 0 && <span className="ip-sub-progress"><ProgressRing percent={(done / subs.length) * 100} size={14} />{done}/{subs.length}</span>}</h3>
        <span className="spacer" />
        {canEdit && <>
          <button type="button" className="btn ghost icon-only sm" aria-label="New sub-issue with all fields" title="New sub-issue…" onClick={() => openCreateIssue({ team_id: issue.team_id, parent_id: issue.id, parent_identifier: issue.identifier, project_id: issue.project_id, cycle_id: issue.cycle_id })}><Icon name="plus" size={15} /></button>
        </>}
      </div>
      {(subs.length > 0 || adding) && <div className="ip-box">
        {subs.map(s => <IssueRow key={s.id} issue={s} properties={['status', 'id', 'priority', 'due', 'assignee']} onUpdated={onChanged} />)}
        {canEdit && adding && <div className="ip-add-row"><Icon name="plus" size={14} className="faint" />
          <input ref={input} autoFocus value={title} onChange={e => setTitle(e.target.value)} placeholder="Sub-issue title, Enter to add" aria-label="New sub-issue title"
            onKeyDown={e => { if (e.key === 'Enter') { e.preventDefault(); add() } if (e.key === 'Escape') { e.stopPropagation(); setAdding(false); setTitle('') } }}
            onBlur={() => { if (!title.trim()) setAdding(false) }} />
        </div>}
      </div>}
      {canEdit && !adding && !asEpic && <button type="button" className="btn ghost sm" style={{ marginTop: subs.length ? 6 : 0, color: 'var(--muted)' }} onClick={() => setAdding(true)}><Icon name="plus" size={14} />Add sub-issue</button>}
      {aiBlocks}
    </section>
  )
}

// ---------- an epic's issues ----------

/** The issues an epic holds (its team's issues with epic_id = it): progress,
 *  a quick add, "Add existing issue…" and taking one out. */
export function EpicIssues({ issue, canEdit, onChanged }: { issue: IssueDetail; canEdit: boolean; onChanged: () => void }) {
  const { toast } = useToast()
  const [title, setTitle] = useState('')
  const [adding, setAdding] = useState(false)
  const [pick, setPick] = useState<Anchor | null>(null)
  const input = useRef<HTMLInputElement>(null)
  const list = issue.epic_issues || []
  const done = list.filter(s => s.state_type === 'completed' || s.state_type === 'canceled').length
  const pct = list.length ? Math.round((done / list.length) * 100) : 0
  const add = async () => {
    if (!title.trim()) return
    try {
      await api.post(`${V1}/issues`, { team_id: issue.team_id, title: title.trim(), epic_id: issue.id, project_id: issue.project_id || 0, cycle_id: issue.cycle_id || 0 })
      setTitle(''); changed(issue); onChanged()
      requestAnimationFrame(() => input.current?.focus())
    } catch (e) { toast((e as Error).message, 'err') }
  }
  const move = async (is: Issue, into: boolean) => {
    try {
      await api.patch(`${V1}/issues/${is.id}`, { epic_id: into ? issue.id : 0 })
      emitChange({ kind: 'issue', team_ids: [issue.team_id], ids: [is.id, issue.id] }); onChanged()
      toast(into ? `${is.identifier} is now in ${issue.identifier}` : `${is.identifier} left ${issue.identifier}`, 'ok', { label: 'Undo', run: async () => {
        await api.patch(`${V1}/issues/${is.id}`, { epic_id: into ? (is.epic_id || 0) : issue.id })
        emitChange({ kind: 'issue', team_ids: [issue.team_id], ids: [is.id, issue.id] }); onChanged()
      } })
    } catch (e) { toast((e as Error).message, 'err') }
  }
  return (
    <section className="ip-sec">
      <div className="ip-sec-head">
        <h3>Issues in this epic {list.length > 0 && <span className="ip-sub-progress"><ProgressRing percent={pct} size={14} />{done}/{list.length}</span>}</h3>
        <span className="spacer" />
        {canEdit && <>
          <button type="button" className="btn ghost icon-only sm" aria-label="Add an existing issue" title="Add an existing issue…" onClick={e => setPick(rectOf(e.currentTarget))}><Icon name="link" size={15} /></button>
          <button type="button" className="btn ghost icon-only sm" aria-label="New issue in this epic with all fields" title="New issue in this epic…" onClick={() => openCreateIssue({ team_id: issue.team_id, epic_id: issue.id, epic_identifier: issue.identifier, project_id: issue.project_id, cycle_id: issue.cycle_id })}><Icon name="plus" size={15} /></button>
        </>}
      </div>
      {list.length > 0 && <div className="epic-bar" role="progressbar" aria-valuenow={pct} aria-valuemin={0} aria-valuemax={100} aria-label={`${pct}% done`}><span style={{ width: `${pct}%` }} /></div>}
      {(list.length > 0 || adding) && <div className="ip-box">
        {list.map(s => <IssueRow key={s.id} issue={s} properties={['status', 'id', 'priority', 'sub_issues', 'due', 'assignee']} onUpdated={onChanged}
          extra={canEdit ? <button type="button" className="btn ghost icon-only xs" title={`Take ${s.identifier} out of the epic`} aria-label={`Take ${s.identifier} out of the epic`} onClick={() => move(s, false)}><Icon name="x" size={13} /></button> : undefined} />)}
        {canEdit && adding && <div className="ip-add-row"><Icon name="plus" size={14} className="faint" />
          <input ref={input} autoFocus value={title} onChange={e => setTitle(e.target.value)} placeholder="Issue title, Enter to add" aria-label="New issue in this epic"
            onKeyDown={e => { if (e.key === 'Enter') { e.preventDefault(); add() } if (e.key === 'Escape') { e.stopPropagation(); setAdding(false); setTitle('') } }}
            onBlur={() => { if (!title.trim()) setAdding(false) }} />
        </div>}
      </div>}
      {!list.length && !adding && <p className="faint small" style={{ margin: '0 0 6px' }}>An epic holds the issues of one bigger piece of work. Add new ones here, or move existing issues in from their Epic field.</p>}
      {canEdit && !adding && <button type="button" className="btn ghost sm" style={{ marginTop: list.length ? 6 : 0, color: 'var(--muted)' }} onClick={() => setAdding(true)}><Icon name="plus" size={14} />Add issue</button>}
      {pick && <IssueSearchPicker anchor={pick} title={`Add to ${issue.identifier}`} teamId={issue.team_id} exclude={[issue.id, ...list.map(s => s.id)]}
        onPick={o => { if (o.team_id !== issue.team_id) { toast('An epic holds issues of its own team', 'err'); return } if (o.is_epic) { toast(`${o.identifier} is an epic itself`, 'err'); return } move(o, true) }} onClose={() => setPick(null)} />}
    </section>
  )
}

// ---------- relations ----------

const REL_LABEL: Record<RelationOut['kind'], string> = { blocks: 'Blocks', blocked_by: 'Blocked by', related: 'Related', duplicate: 'Duplicate of', duplicated_by: 'Duplicated by' }

export function Relations({ issue, canEdit, onChanged, addRef }: { issue: IssueDetail; canEdit: boolean; onChanged: () => void; addRef?: React.MutableRefObject<((a: Anchor) => void) | null> }) {
  const { toast } = useToast()
  const app = useApp()
  const [menu, setMenu] = useState<Anchor | null>(null)
  const [pick, setPick] = useState<{ type: RelationOut['kind']; at: Anchor } | null>(null)
  if (addRef) addRef.current = (a: Anchor) => setMenu(a)
  const add = async (type: string, other: Issue) => {
    try { await api.post(`${V1}/issues/${issue.id}/relations`, { type, issue: other.identifier }); changed(issue); onChanged() } catch (e) { toast((e as Error).message, 'err') }
  }
  const remove = async (r: RelationOut) => { try { await api.del(`${V1}/relations/${r.id}`); changed(issue); onChanged() } catch (e) { toast((e as Error).message, 'err') } }
  const kinds = (Object.keys(REL_LABEL) as RelationOut['kind'][]).filter(k => issue.relations.some(r => r.kind === k))
  const ui = <>
    {menu && <Menu anchor={menu} width={210} onClose={() => setMenu(null)} items={[
      { heading: 'Add a relation' },
      { label: 'Blocks…', icon: 'alert-triangle', onSelect: () => setPick({ type: 'blocks', at: menu }) },
      { label: 'Blocked by…', icon: 'alert-triangle', onSelect: () => setPick({ type: 'blocked_by', at: menu }) },
      { label: 'Related to…', icon: 'link', onSelect: () => setPick({ type: 'related', at: menu }) },
      { label: 'Duplicate of…', icon: 'copy', onSelect: () => setPick({ type: 'duplicate', at: menu }) },
    ]} />}
    {pick && <IssueSearchPicker anchor={pick.at} title={`${issue.identifier} ${REL_LABEL[pick.type].toLowerCase()}…`} exclude={[issue.id, ...issue.relations.map(r => r.issue.id)]} teamId={issue.team_id}
      onPick={o => add(pick.type, o)} onClose={() => setPick(null)} />}
  </>
  if (!issue.relations.length) return ui
  return (
    <section className="ip-sec">
      <div className="ip-sec-head"><h3>Relations <span className="count">{issue.relations.length}</span></h3><span className="spacer" />
        {canEdit && <button type="button" className="btn ghost icon-only sm" aria-label="Add a relation" title="Add a relation" onClick={e => setMenu(rectOf(e.currentTarget))}><Icon name="plus" size={15} /></button>}</div>
      <div className="ip-box">
        {kinds.map(k => <React.Fragment key={k}>
          <div className="rel-group">{REL_LABEL[k]}</div>
          {issue.relations.filter(r => r.kind === k).map(r => (
            <div key={r.id} className="rel-row">
              <StatusIcon state={app.state(r.issue.state_id)} />
              <IssueLink identifier={r.issue.identifier} title={r.issue.title} done={r.issue.state_type === 'completed' || r.issue.state_type === 'canceled'} />
              {canEdit && <button type="button" className="btn ghost icon-only xs x-btn" aria-label="Remove the relation" title="Remove" onClick={() => remove(r)}><Icon name="x" size={13} /></button>}
            </div>
          ))}
        </React.Fragment>)}
      </div>
      {ui}
    </section>
  )
}

// ---------- attachments ----------

const ATT_ICON: Record<string, string> = { file: 'file', link: 'link', commit: 'git-commit', pull_request: 'git-pr', event: 'calendar', task: 'check-circle', note: 'note', review: 'review', document: 'file-text', file_link: 'file' }
const ATT_KIND: Record<string, string> = { commit: 'Commit', pull_request: 'Pull request', event: 'Pocket Calendar', task: 'Pocket Tasks', note: 'Pocket Notes', review: 'Review', document: 'Document' }

export function useUploader(issue: IssueDetail, onChanged: () => void) {
  const { toast } = useToast()
  const [busy, setBusy] = useState(false)
  const send = async (files: File[]) => {
    if (!files.length) return
    setBusy(true)
    try {
      for (const f of files) await upload<Attachment>(`${V1}/issues/${issue.id}/attachments`, 'file', f)
      toast(files.length === 1 ? `Attached ${files[0].name}` : `Attached ${files.length} files`)
      changed(issue); onChanged()
    } catch (e) { toast((e as Error).message, 'err') } finally { setBusy(false) }
  }
  return { busy, send }
}

// What opens in the page instead of a new tab: pictures, plain text, video and sound
// (PDFs keep their tab: the browser's viewer won't run in the sandboxed frame).
function previewKind(a: Attachment): '' | 'image' | 'text' | 'video' | 'audio' {
  if (a.kind !== 'file' || !a.url) return ''
  const m = (a.mime || '').toLowerCase()
  const ext = (a.file_name || a.title || '').toLowerCase().split('.').pop() || ''
  if (m.startsWith('image/') && m !== 'image/svg+xml' || ['png', 'jpg', 'jpeg', 'gif', 'webp', 'avif', 'bmp'].includes(ext)) return 'image'
  if (m === 'text/plain' || ['txt', 'log', 'md', 'csv'].includes(ext)) return 'text'
  if (m.startsWith('video/') || ['mp4', 'webm', 'mov'].includes(ext)) return 'video'
  if (m.startsWith('audio/') || ['mp3', 'm4a', 'wav', 'ogg'].includes(ext)) return 'audio'
  return ''
}

// A picture is a tile in the grid: just the picture (its name on hover); clicking it previews,
// the cross removes it. If it won't load, the tile shows the file icon and the name instead.
function AttTile({ a, onOpen, onRemove }: { a: Attachment; onOpen: (e: React.MouseEvent) => void; onRemove?: () => void }) {
  const [broken, setBroken] = useState(false)
  const name = a.file_name || a.title || ''
  return <div className="att-tile">
    <a href={a.url} target="_blank" rel="noreferrer" onClick={onOpen} title={`${name}${a.size ? ` · ${bytes(a.size)}` : ''} · ${ago(a.created_at)}`} aria-label={`Preview ${name}`}>
      {broken ? <span className="att-tile-broken"><Icon name="file" size={20} /><small>{name}</small></span>
        : <img src={a.url} alt={name} loading="lazy" decoding="async" onError={() => setBroken(true)} />}
    </a>
    {onRemove && <button type="button" className="att-tile-x" aria-label={`Remove ${name}`} title="Remove" onClick={onRemove}><Icon name="x" size={14} /></button>}
  </div>
}

// AttachmentPreview shows a file over the issue; ← → go through the others that preview.
function AttachmentPreview({ files, index, onIndex, onClose }: { files: Attachment[]; index: number; onIndex: (i: number) => void; onClose: () => void }) {
  const a = files[index]
  const kind = previewKind(a)
  const many = files.length > 1
  const go = (d: number) => onIndex((index + d + files.length) % files.length)
  useEffect(() => {
    if (!many) return
    const h = (e: KeyboardEvent) => {
      if ((e.target as HTMLElement)?.closest?.('input, textarea, [contenteditable]')) return
      if (e.key === 'ArrowLeft') { e.preventDefault(); go(-1) }
      if (e.key === 'ArrowRight') { e.preventDefault(); go(1) }
    }
    window.addEventListener('keydown', h)
    return () => window.removeEventListener('keydown', h)
  })
  const name = a.file_name || a.title
  const title = <span className="att-pv-title">{name}<small>{[a.size ? bytes(a.size) : '', many ? `${index + 1} of ${files.length}` : ''].filter(Boolean).join(' · ')}</small></span>
  const dl = a.url + (a.url.includes('?') ? '&' : '?') + 'download=1'
  return (
    <Modal title={title} onClose={onClose} size="xl" className="att-preview"
      footer={<>
        {many && <><button type="button" className="btn ghost sm" onClick={() => go(-1)} aria-label="Previous file"><Icon name="chevron-left" size={15} /></button>
          <button type="button" className="btn ghost sm" onClick={() => go(1)} aria-label="Next file"><Icon name="chevron-right" size={15} /></button></>}
        <span className="spacer" />
        <a className="btn ghost sm" href={dl} download={name}><Icon name="download" size={14} />Download</a>
        <a className="btn ghost sm" href={a.url} target="_blank" rel="noreferrer"><Icon name="external" size={14} />Open in a new tab</a>
      </>}>
      <div className={`att-pv-body ${kind}`}>
        {kind === 'image' && <img key={a.id} src={a.url} alt={name} />}
        {kind === 'text' && <iframe key={a.id} src={a.url} title={name} />}
        {kind === 'video' && <video key={a.id} src={a.url} controls autoPlay />}
        {kind === 'audio' && <audio key={a.id} src={a.url} controls autoPlay />}
      </div>
    </Modal>
  )
}

export function Attachments({ issue, canEdit, onChanged, uploader }: { issue: IssueDetail; canEdit: boolean; onChanged: () => void; uploader: ReturnType<typeof useUploader> }) {
  const { toast } = useToast()
  const file = useRef<HTMLInputElement>(null)
  const [link, setLink] = useState(false)
  const [slack, setSlack] = useState<Attachment | null>(null)
  const prs = usePRDetails(issue)
  const review = usePRReview(issue.attachment_list)
  const [prOpen, setPrOpen] = useState<number | null>(null)
  const list = issue.attachment_list
  // pictures go in a grid of thumbnails above the other attachments (and come first in the preview)
  const pictures = list.filter(a => previewKind(a) === 'image')
  const others = list.filter(a => previewKind(a) !== 'image')
  const previews = [...pictures, ...others.filter(a => previewKind(a))]
  const [preview, setPreview] = useState<number | null>(null)
  // a plain click previews; ⌘/Ctrl/Shift-click or middle click still opens a tab
  const openPreview = (a: Attachment) => (e: React.MouseEvent) => {
    if (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button !== 0) return
    const i = previews.findIndex(p => p.id === a.id)
    if (i < 0) return
    e.preventDefault()
    setPreview(i)
  }
  const remove = async (a: Attachment) => { try { await api.del(`${V1}/attachments/${a.id}`); changed(issue); onChanged() } catch (e) { toast((e as Error).message, 'err') } }
  const addLink = async (url: string) => {
    setLink(false)
    try { await api.post(`${V1}/issues/${issue.id}/attachments`, { url: /^https?:\/\//.test(url) ? url : 'https://' + url }); changed(issue); onChanged() } catch (e) { toast((e as Error).message, 'err') }
  }
  if (!list.length && !canEdit) return null
  return (
    <section className="ip-sec">
      <div className="ip-sec-head"><h3>Attachments {list.length > 0 && <span className="count">{list.length}</span>}</h3>{uploader.busy && <Spinner />}<span className="spacer" />
        {canEdit && <>
          <button type="button" className="btn ghost sm" onClick={() => file.current?.click()}><Icon name="upload" size={14} />Upload</button>
          <button type="button" className="btn ghost sm" onClick={() => setLink(true)}><Icon name="link" size={14} />Link</button>
          <input ref={file} type="file" multiple hidden onChange={e => { uploader.send([...(e.target.files || [])]); e.target.value = '' }} />
        </>}
      </div>
      {list.length > 0 ? <div className="ip-box">
        {pictures.length > 0 && <div className="att-grid">
          {pictures.map(a => <AttTile key={a.id} a={a} onOpen={openPreview(a)} onRemove={canEdit ? () => remove(a) : undefined} />)}
        </div>}
        {others.map(a => {
          const sub = [ATT_KIND[a.kind], a.subtitle && a.kind !== 'event' ? a.subtitle : a.kind === 'event' && a.subtitle ? a.subtitle.replace('T', ' ').slice(0, 16) : '', a.kind === 'file' && a.size ? bytes(a.size) : '', ago(a.created_at)].filter(Boolean).join(' · ')
          const pr = prs[a.id]
          const statusError = a.kind === 'pull_request' ? (a.meta as { status_error?: string } | null)?.status_error : ''
          const remove_ = canEdit && <button type="button" className="btn ghost icon-only xs x-btn" aria-label="Remove the attachment" title="Remove" onClick={() => remove(a)}><Icon name="x" size={13} /></button>
          // a pull request: the title across the row with its state, then where it is, then checks, comments and actions
          if (a.kind === 'pull_request') return (
            <Fragment key={a.id}>
            <div className="att-row pr-row">
              <span className="att-ico pull_request"><Icon name={ATT_ICON[a.kind] || 'paperclip'} size={15} /></span>
              <div className="pr-body">
                <div className="pr-head">
                  {a.url ? <a href={a.url} target="_blank" rel="noreferrer">{a.title || a.url}</a> : <span>{a.title}</span>}
                  {statusError && <span className="att-warn" title={`Status not updated: ${statusError}`}><Icon name="alert-triangle" size={13} /></span>}
                  {a.state && <span className={`att-state ${a.state.toLowerCase()}`}>{a.state}</span>}
                  {remove_}
                </div>
                <small className="pr-meta">{[a.subtitle, ago(a.created_at)].filter(Boolean).join(' · ')}</small>
                <div className="pr-foot">
                  {pr && <PRSummary d={pr} open={prOpen === a.id} onToggle={() => setPrOpen(v => v === a.id ? null : a.id)} />}
                  <span className="pr-actions">
                    {pr && <FixPromptButton d={pr} issue={issue} />}
                    {a.url && <PRReviewButton pr={a} state={review} />}
                    {canEdit && a.url && <button type="button" className="btn ghost sm att-slack" title="Send this pull request to Slack with a short summary" onClick={() => setSlack(a)}><Icon name="message" size={13} />Slack</button>}
                  </span>
                </div>
              </div>
            </div>
            {pr && prOpen === a.id && <PRDetailsList d={pr} />}
            </Fragment>
          )
          return (
            <Fragment key={a.id}>
            <div className="att-row">
              <span className={`att-ico ${a.kind}`}><Icon name={ATT_ICON[a.kind] || 'paperclip'} size={15} /></span>
              <span className="att-main">{a.url ? <a href={a.url} target="_blank" rel="noreferrer" onClick={openPreview(a)} title={previewKind(a) ? 'Preview (⌘-click: new tab)' : undefined}>{a.title || a.file_name || a.url}</a> : <span className="att-title">{a.title}</span>}<small>{sub}</small></span>
              {a.state && <span className={`att-state ${a.state.toLowerCase()}`}>{a.state}</span>}
              {remove_}
            </div>
            </Fragment>
          )
        })}
      </div> : <div className="drop-zone">Drop files here, paste images into the description, or link commits by mentioning {issue.identifier} in git.</div>}
      {link && <Prompt title="Add a link" placeholder="https://…" button="Add" onDone={addLink} onClose={() => setLink(false)} />}
      {slack && <SlackSend issue={issue} pr={slack} onClose={() => setSlack(null)} onSent={onChanged} />}
      {preview !== null && previews[preview] && <AttachmentPreview files={previews} index={preview} onIndex={setPreview} onClose={() => setPreview(null)} />}
    </section>
  )
}

// ---------- notes ----------

interface IssueNote { id: string; title: string; folder: string; snippet: string; modified: number; url: string }

/** The person's notes in Pocket Notes that link to the issue. Nothing is stored here: a note is
 *  linked when its text links to the issue, so New note starts one with the link in it and Link a
 *  note adds the link to the end of one. */
export function IssueNotes({ issue, openId, onOpen, onUnlinked, canShare, onShared }: {
  issue: IssueDetail; openId?: string; onOpen?: (n: { id: string; title: string; url: string }) => void; onUnlinked?: (id: string) => void
  canShare?: boolean; onShared?: (n: SharedNote) => void
}) {
  const { toast } = useToast()
  const { user } = useApp()
  const [data, setData] = useState<RelatedSection<IssueNote> | null>(null)
  const [at, setAt] = useState<Anchor | null>(null)
  const [menu, setMenu] = useState<{ n: IssueNote; anchor: Anchor } | null>(null)
  const [tick, setTick] = useState(0)
  useEffect(() => {
    let live = true
    api.get<RelatedSection<IssueNote>>(`${V1}/issues/${issue.id}/notes`).then(d => live && setData(d))
      .catch(e => live && setData({ status: 'error', detail: (e as Error).message, app_url: '', items: [] }))
    return () => { live = false }
  }, [issue.id, tick])
  // a note started with New note opens in another tab: look again when the person comes back
  useEffect(() => {
    const again = () => { if (document.visibilityState === 'visible') setTick(t => t + 1) }
    document.addEventListener('visibilitychange', again)
    return () => document.removeEventListener('visibilitychange', again)
  }, [])
  const ok = data?.status === 'ok'
  const link = async (n: { id: string; title: string }) => {
    setAt(null)
    try {
      const r = await api.post<{ id: string; title: string; url: string }>(`${V1}/issues/${issue.id}/notes`, { note_id: n.id })
      toast(`Linked “${n.title || 'Untitled'}”`); setTick(t => t + 1)
      onOpen?.({ id: r.id, title: r.title || n.title, url: r.url })
    } catch (e) { toast((e as Error).message, 'err') }
  }
  const unlink = async (n: IssueNote) => {
    try {
      await api.del(`${V1}/issues/${issue.id}/notes/${n.id}`)
      setData(d => d && { ...d, items: d.items.filter(x => x.id !== n.id) })
      toast(`“${n.title || 'Untitled'}” is no longer linked to ${issue.identifier}`)
      onUnlinked?.(n.id)
    } catch (e) { toast((e as Error).message, 'err') }
  }
  // the copy of a note this person shared on the issue (Share again replaces it)
  const copyOf = (n: IssueNote) => issue.shared_notes.find(x => x.source_note === n.id && x.created_by === user?.id)
  const share = async (n: IssueNote) => {
    try {
      const r = await api.post<{ note: SharedNote; replaced: boolean }>(`${V1}/issues/${issue.id}/notes/${n.id}/share`)
      toast(r.replaced ? `Updated the shared copy of “${r.note.title}”` : `Shared “${r.note.title}” with the team — your note stays private`)
      changed(issue)
      onShared?.(r.note)
    } catch (e) { toast((e as Error).message, 'err') }
  }
  const menuItems = (n: IssueNote): MenuItem[] => [
    ...(onOpen ? [{ label: 'Open beside the issue', icon: 'sidebar', onSelect: () => onOpen(n) }] : []),
    ...(canShare ? [copyOf(n)
      ? { label: 'Share again', icon: 'share', hint: 'replaces the copy', onSelect: () => share(n) }
      : { label: 'Share to issue', icon: 'share', hint: 'a copy for the team', onSelect: () => share(n) }] : []),
    { label: 'Open in Pocket Notes', icon: 'external', onSelect: () => window.open(n.url, '_blank', 'noopener') },
    { label: 'Copy link to the note', icon: 'link', onSelect: () => { navigator.clipboard?.writeText(n.url); toast('Link copied') } },
    'sep',
    { label: 'Remove link', icon: 'x', danger: true, hint: 'keeps the note', onSelect: () => unlink(n) },
  ]
  const items = data?.items || []
  return (
    <section className="ip-sec">
      <div className="ip-sec-head"><h3>Notes {items.length > 0 && <span className="count">{items.length}</span>}</h3>{!data && <Spinner />}<span className="spacer" />
        <span title={ok ? undefined : data?.detail}>
          {ok && data.new_url ? <a className="btn ghost sm" href={data.new_url} target="_blank" rel="noreferrer"><Icon name="plus" size={14} />New note</a>
            : <button type="button" className="btn ghost sm" disabled><Icon name="plus" size={14} />New note</button>}
        </span>
        <span title={ok ? undefined : data?.detail}>
          <button type="button" className="btn ghost sm" disabled={!ok} onClick={e => setAt(rectOf(e.currentTarget))}><Icon name="link" size={14} />Link a note</button>
        </span>
      </div>
      {items.length > 0 ? <div className="ip-box">
        {items.map(n => (
          <div key={n.id} className={`att-row ${openId === n.id ? 'open' : ''} ${menu?.n.id === n.id ? 'menu-open' : ''}`}
            onContextMenu={e => { e.preventDefault(); setMenu({ n, anchor: { x: e.clientX, y: e.clientY, w: 0, h: 0 } }) }}>
            <span className="att-ico note"><Icon name="note" size={15} /></span>
            <span className="att-main"><a href={n.url} target="_blank" rel="noreferrer" title={onOpen ? 'Open beside the issue (⌘-click: new tab)' : undefined}
              onClick={e => { if (onOpen && !e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0) { e.preventDefault(); onOpen(n) } }}>{n.title || 'Untitled'}</a><small>{[n.folder || 'Pocket Notes', n.modified ? ago(n.modified) : ''].filter(Boolean).join(' · ')}</small></span>
            {copyOf(n) && <span className="shared-pill" title="A copy is shared with the team (right-click: Share again)"><Icon name="users" size={11} />Shared</span>}
          </div>
        ))}
      </div> : data && <p className="muted small ip-note-empty">{ok ? `Your notes in Pocket Notes that link to ${issue.identifier} show up here.` : data.detail}</p>}
      {at && <NoteSearch anchor={at} onClose={() => setAt(null)} onPick={link} />}
      {menu && <Menu items={menuItems(menu.n)} anchor={menu.anchor} onClose={() => setMenu(null)} width={240} />}
    </section>
  )
}

// ---------- shared notes ----------

/** The team's notes on the issue: everyone on the team sees and edits them (stored here, with the issue). */
export function SharedNotes({ issue, canEdit, openId, onOpen }: { issue: IssueDetail; canEdit: boolean; openId?: string; onOpen: (n: SharedNote) => void }) {
  const app = useApp()
  const { toast } = useToast()
  const [menu, setMenu] = useState<{ n: SharedNote; anchor: Anchor } | null>(null)
  const [deleting, setDeleting] = useState<SharedNote | null>(null)
  const [busy, setBusy] = useState(false)
  const list = issue.shared_notes
  const create = async () => {
    setBusy(true)
    try {
      const n = await api.post<SharedNote>(`${V1}/issues/${issue.id}/shared-notes`, { title: 'Untitled' })
      changed(issue)
      onOpen(n)
    } catch (e) { toast((e as Error).message, 'err') } finally { setBusy(false) }
  }
  const remove = async (n: SharedNote) => {
    try {
      await api.del(`${V1}/issues/${issue.id}/shared-notes/${n.id}`)
      toast(`Deleted “${n.title}”`)
      changed(issue)
    } catch (e) { toast((e as Error).message, 'err') }
  }
  const sub = (n: SharedNote) => {
    const by = app.person(n.source_note ? n.created_by : n.updated_by || n.created_by)
    if (n.source_note) return `${by ? personName(by) : 'Someone'} shared it from their notes · ${ago(n.shared_at || n.updated_at)}`
    return `${by ? `${personName(by)} · ` : ''}edited ${ago(n.updated_at)}`
  }
  const href = (n: SharedNote) => sharedNoteURL(issue.identifier, n.id)
  const menuItems = (n: SharedNote): MenuItem[] => [
    { label: 'Open beside the issue', icon: 'sidebar', onSelect: () => onOpen(n) },
    { label: 'Open as a page', icon: 'external', onSelect: () => window.open(appURL(href(n)), '_blank', 'noopener') },
    { label: 'Copy link', icon: 'link', onSelect: () => { navigator.clipboard?.writeText(appURL(href(n))); toast('Link copied') } },
    'sep',
    { label: 'Delete…', icon: 'trash', danger: true, disabled: !canEdit, onSelect: () => setDeleting(n) },
  ]
  return (
    <section className="ip-sec">
      <div className="ip-sec-head"><h3>Shared notes {list.length > 0 && <span className="count">{list.length}</span>}<span className="team-tag" title="Everyone on the team sees and edits these"><Icon name="users" size={12} />Team</span></h3><span className="spacer" />
        {canEdit && <button type="button" className="btn ghost sm" disabled={busy} onClick={create}><Icon name="plus" size={14} />New shared note</button>}
      </div>
      {list.length > 0 ? <div className="ip-box">
        {list.map(n => (
          <div key={n.id} className={`att-row ${openId === String(n.id) ? 'open' : ''} ${menu?.n.id === n.id ? 'menu-open' : ''}`}
            onContextMenu={e => { e.preventDefault(); setMenu({ n, anchor: { x: e.clientX, y: e.clientY, w: 0, h: 0 } }) }}>
            <span className="att-ico shared"><Icon name="users" size={15} /></span>
            <span className="att-main"><a href={href(n)} title="Open beside the issue (⌘-click: new tab)"
              onClick={e => { if (!e.metaKey && !e.ctrlKey && !e.shiftKey && e.button === 0) { e.preventDefault(); onOpen(n) } }}>{n.title || 'Untitled'}</a><small>{sub(n)}</small></span>
          </div>
        ))}
      </div> : <p className="muted small ip-note-empty">Notes for everyone on the team. Write one here, or share one of your own notes from Notes below (right-click → Share to issue).</p>}
      {menu && <Menu items={menuItems(menu.n)} anchor={menu.anchor} onClose={() => setMenu(null)} width={220} />}
      {deleting && <Confirm title="Delete this shared note?" message={<>“{deleting.title}” will be deleted for everyone on the team. Notes it was shared from stay as they are.</>} confirmLabel="Delete"
        onCancel={() => setDeleting(null)} onConfirm={() => { const n = deleting; setDeleting(null); remove(n) }} />}
    </section>
  )
}

// ---------- contacts ----------

export function Contacts({ issue, canEdit, onChanged, addRef }: { issue: IssueDetail; canEdit: boolean; onChanged: () => void; addRef?: React.MutableRefObject<((a: Anchor) => void) | null> }) {
  const { toast } = useToast()
  const [at, setAt] = useState<Anchor | null>(null)
  if (addRef) addRef.current = (a: Anchor) => setAt(a)
  const remove = async (id: number) => { try { await api.del(`${V1}/contact-links/${id}`); changed(issue); onChanged() } catch (e) { toast((e as Error).message, 'err') } }
  const pop = at && <ContactPicker anchor={at} onClose={() => setAt(null)} onPick={async c => {
    try { await api.post(`${V1}/issues/${issue.id}/contacts`, c); changed(issue); onChanged(); setAt(null) } catch (e) { toast((e as Error).message, 'err') }
  }} />
  if (!issue.contacts.length) return pop || null
  return (
    <section className="ip-sec">
      <div className="ip-sec-head"><h3>Contacts <span className="count">{issue.contacts.length}</span></h3><span className="spacer" />
        {canEdit && <button type="button" className="btn ghost icon-only sm" aria-label="Add a contact" title="Add a contact" onClick={e => setAt(rectOf(e.currentTarget))}><Icon name="plus" size={15} /></button>}</div>
      <div className="ip-box">
        {issue.contacts.map(c => (
          <div key={c.id} className="ct-row">
            <span className="att-ico"><Icon name="user" size={15} /></span>
            <span className="ct-main">{c.url ? <a href={c.url} target="_blank" rel="noreferrer">{c.name}</a> : <span>{c.name}</span>}<small>{[c.role, c.org, c.email].filter(Boolean).join(' · ')}</small></span>
            {canEdit && <button type="button" className="btn ghost icon-only xs x-btn" aria-label="Remove the contact" title="Remove" onClick={() => remove(c.id)}><Icon name="x" size={13} /></button>}
          </div>
        ))}
      </div>
      {pop}
    </section>
  )
}

/** Search Pocket Contacts (or type a name and an email when it isn't connected). */
export function ContactPicker({ anchor, onPick, onClose }: { anchor: Anchor; onPick: (c: Partial<ContactSuggestion> & { name: string }) => void; onClose: () => void }) {
  const [q, setQ] = useState('')
  const [hits, setHits] = useState<ContactSuggestion[]>([])
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const [manual, setManual] = useState({ name: '', email: '' })
  useEffect(() => {
    let live = true
    setBusy(true)
    const t = window.setTimeout(() => {
      api.get<ContactSuggestion[]>(`${V1}/contacts/suggest?q=${encodeURIComponent(q)}`).then(r => { if (live) { setHits(r || []); setErr('') } })
        .catch(e => { if (live) setErr((e as Error).message) }).finally(() => live && setBusy(false))
    }, 200)
    return () => { live = false; window.clearTimeout(t) }
  }, [q])
  return (
    <Popover anchor={anchor} onClose={onClose} prefer="below" width={340} label="Add a contact">
      <div className="contact-pop">
        <div className="pick-search" style={{ border: '1px solid var(--border)', borderRadius: 8 }}><Icon name="search" size={14} /><input autoFocus value={q} onChange={e => setQ(e.target.value)} placeholder="Search Pocket Contacts…" /></div>
        {err ? <div className="callout warn small"><Icon name="alert" size={14} /><span>{err}</span></div> : null}
        {!err && hits.map(c => <button key={c.contact_id} type="button" className="contact-hit" onClick={() => onPick({ contact_id: c.contact_id, name: c.name, email: c.email, org: c.org, url: c.url })}>
          <span className="att-ico"><Icon name="user" size={14} /></span><span className="grow"><span>{c.name}</span><small>{[c.org, c.email].filter(Boolean).join(' · ')}</small></span></button>)}
        {!err && !busy && !hits.length && <div className="muted small" style={{ padding: '4px 6px' }}>No contacts match.</div>}
        <form className="stack tight" onSubmit={e => { e.preventDefault(); if (manual.name.trim() || manual.email.trim()) onPick({ name: manual.name.trim() || manual.email.trim(), email: manual.email.trim() }) }}>
          <div className="faint xsmall">Or add someone by hand</div>
          <div className="row"><input value={manual.name} onChange={e => setManual({ ...manual, name: e.target.value })} placeholder="Name" style={{ height: 32 }} />
            <input value={manual.email} onChange={e => setManual({ ...manual, email: e.target.value })} placeholder="Email" type="email" style={{ height: 32 }} /></div>
          <button type="submit" className="btn sm" disabled={!manual.name.trim() && !manual.email.trim()}>Add</button>
        </form>
      </div>
    </Popover>
  )
}
