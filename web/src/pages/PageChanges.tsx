// Next release → Page changes: the pages it adds to the app, renames, moves or
// removes, who sees each, and the page approvers' OK (internal/server/page_changes.go).
import { useState } from 'react'
import { Link } from 'react-router-dom'
import { useApp } from '../lib/app-context'
import type { Team } from '../lib/types'
import { putPageOK, relDay, type MenuPage, type PageChange, type PageChanges } from '../lib/releases'
import { Icon } from '../components/icons'
import { personName } from '../components/issue-bits'
import { errMsg, Spinner, useToast } from '../components/ui'

const names = (list: string[]) => list.length > 1 ? `${list.slice(0, -1).join(', ')} and ${list[list.length - 1]}` : list[0] || ''

const kindWord: Record<PageChange['kinds'][number], string> = {
  added: 'New', removed: 'Removed', renamed: 'Renamed', moved: 'Moved', audience: 'Who sees it', opened: 'Now open', declared: 'New',
}

/** "Everyone", "Only admins", "Some users". */
const whoWord = (p: Pick<MenuPage, 'who'>) => p.who === 'everyone' ? 'Everyone' : p.who === 'admins' ? 'Only admins' : 'Some users'
const whoTitle = (p: MenuPage) => p.who === 'some' && p.why?.length ? `Depends on ${names(p.why)} in the menu’s code` : undefined

function Who({ page }: { page: MenuPage }) {
  return <span className={`rel-page-who ${page.who}`} title={whoTitle(page)}>
    <Icon name={page.who === 'admins' ? 'lock' : 'users'} size={12} />{whoWord(page)}{page.internal && <span className="rel-page-internal">Internal</span>}
  </span>
}

/** What is different, in words. */
function what(c: PageChange): string {
  const { now, was } = c
  if (c.kinds.includes('declared')) return 'Named in its pull request, but not found in the menu'
  if (!now) return `Was in ${was?.section || 'the menu'}`
  if (!was) return [c.replaces.length ? `Replaces ${names(c.replaces)}` : '', now.soon ? 'Shown as coming soon' : ''].filter(Boolean).join(' · ')
  const out: string[] = []
  if (c.kinds.includes('opened')) out.push('Was “coming soon”')
  if (was.label !== now.label) out.push(`Was called ${was.label}`)
  if (was.section !== now.section) out.push(`Moved from ${was.section || 'no section'} to ${now.section || 'no section'}`)
  if (c.kinds.includes('audience')) {
    if (was.who !== now.who) out.push(`Seen by ${whoWord(was).toLowerCase()} before`)
    else if (was.internal === now.internal) out.push('The conditions for who sees it changed')
    if (was.internal !== now.internal) out.push(now.internal ? 'Now marked Internal' : 'No longer marked Internal')
  }
  return out.join(' · ')
}

/** On the other release views: how many page changes still wait for an OK. */
export function PagesWaiting({ pages, onView }: { pages: PageChanges; onView: () => void }) {
  if (!pages.waiting) return null
  const list = pages.changes.filter(c => !c.ok_at).map(c => c.label)
  return <div className="callout warn rel-testing" role="status"><Icon name="alert-triangle" size={16} /><div>
    <strong>{pages.waiting === 1 ? '1 page change waits for an OK' : `${pages.waiting} page changes wait for an OK`} – check before pushing.</strong>
    <div>{names(list.length > 5 ? [...list.slice(0, 5), `${list.length - 5} more`] : list)}</div>
    <button type="button" className="link-btn" onClick={onView}>View page changes</button>
  </div></div>
}

export default function PageChangesPanel({ team, pages, canAdmin, approvers, onChanged }: {
  team: Team; pages: PageChanges; canAdmin: boolean; approvers: number[]; onChanged: () => void
}) {
  const app = useApp()
  const { toast } = useToast()
  const [busy, setBusy] = useState('')
  const [open, setOpen] = useState(false)
  if (pages.error) return <div className="callout warn rel-testing" role="status"><Icon name="alert-triangle" size={16} /><div>
    <strong>Page changes couldn’t be checked.</strong> {pages.error}
    {canAdmin && <> <Link to={`/team/${team.key}/settings/releases`}>Release settings</Link></>}
  </div></div>
  if (!pages.changes.length) return <p className="rel-pages-none"><Icon name="check" size={14} />No page is added, renamed, moved or removed since {pages.base}.</p>
  const set = async (c: PageChange, ok: boolean) => {
    setBusy(c.print)
    try {
      await putPageOK(team.key, c.print, ok)
      toast(ok ? `${c.label}: page OK given` : `${c.label}: OK taken back`, 'ok', { label: 'Undo', run: async () => { await putPageOK(team.key, c.print, !ok); onChanged() } })
    } catch (e) { toast(errMsg(e), 'err') } finally { setBusy(''); onChanged() }
  }
  const who = approvers.map(id => personName(app.person(id)).split(' ')[0])
  const done = !pages.waiting
  return (
    <section className={`rel-pages ${done ? 'done' : ''}`} aria-label="Page changes">
      <header>
        <Icon name={done ? 'check-circle' : 'alert-triangle'} size={16} />
        <h3>Page changes</h3>
        <span>{done ? `All ${pages.changes.length > 1 ? `${pages.changes.length} ` : ''}OK` : `${pages.waiting} ${pages.waiting === 1 ? 'waits' : 'wait'} for an OK from ${who.length ? (who.length > 1 ? `${who.slice(0, -1).join(', ')} or ${who[who.length - 1]}` : who[0]) : 'a team admin'}`}</span>
        {done && <button type="button" className="link-btn" aria-expanded={open} onClick={() => setOpen(o => !o)}>{open ? 'Hide' : 'Show'}</button>}
      </header>
      {(!done || open) && pages.changes.map(c => {
        const text = what(c)
        return <article key={c.print} className="rel-page-row">
          <div className="rel-page-main">
            <div className="rel-page-name">
              {c.kinds.map(k => <span key={k} className={`rel-page-kind ${k}`}>{kindWord[k]}</span>)}
              <strong>{c.label}</strong>
              {c.now ? <Who page={c.now} /> : c.declared && <span className="rel-page-who">{c.declared === 'admins' ? 'Only admins' : 'Everyone'}, says the pull request</span>}
            </div>
            {text && <div className="rel-page-what">{text}</div>}
            {c.warnings.map(w => <div key={w} className="rel-page-warn"><Icon name="alert-triangle" size={13} /><span>{w}</span></div>)}
            {c.prs.length > 0 && <div className="rel-page-from">{c.prs.map(pr => <span key={pr.number}>
              {pr.issues.map(i => <Link key={i.identifier} to={`/issue/${i.identifier}`} title={i.title}>{i.identifier}</Link>)}
              <a href={pr.url} target="_blank" rel="noreferrer" title={pr.title}>#{pr.number}</a>
              <span className="ellipsis">{pr.issues[0]?.title || pr.title}</span>
            </span>)}</div>}
          </div>
          {c.ok_at ? <span className="rel-page-done"><span className="rel-ok"><Icon name="check" size={14} />OK · {c.ok_by ? personName(app.person(c.ok_by)).split(' ')[0] : 'someone'} · {relDay(c.ok_at)}</span>
            {pages.can_ok && <button type="button" className="link-btn" disabled={busy === c.print} onClick={() => set(c, false)}>Take back</button>}</span>
            : pages.can_ok ? <button type="button" className="btn" disabled={!!busy} aria-label={`Page OK for ${c.label}`} onClick={() => set(c, true)}>{busy === c.print ? <Spinner size={13} /> : <Icon name="check" size={14} />}Page OK</button>
            : <span className="rel-wait small">Waits for OK</span>}
        </article>
      })}
    </section>
  )
}
