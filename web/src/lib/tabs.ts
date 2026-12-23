// Issues as tabs along the top, like a browser (and Pocket AI's threads):
// every issue you open gets one. Each tab remembers its Pocket AI panel, so
// going back to it shows the conversation beside the issue again. Kept per
// browser (localStorage).
import { useSyncExternalStore } from 'react'
import { REMOTE } from './api'
import type { StateType, StickyColor } from './types'

/** One tab of the panel beside an issue: a Pocket AI conversation, a note or a shared note. */
export type DockTabSaved = { kind: 'ai' | 'note' | 'shared'; url: string; title: string; id?: string }
export type IssueTab = { ref: string; title: string; type?: StateType; note?: { body: string; color: StickyColor } | null; dock?: { url: string; title: string } | null; docks?: DockTabSaved[]; dockActive?: number }

// each workspace keeps its own tabs (a connected instance's ATH-1 is not this one's)
const KEY = REMOTE ? `pp-tabs-r${REMOTE}` : 'pp-tabs'
const CLOSED = REMOTE ? `pp-tabs-closed-r${REMOTE}` : 'pp-tabs-closed'

function read(key: string): IssueTab[] {
  try { const v = JSON.parse(localStorage.getItem(key) || '[]'); return Array.isArray(v) ? v.filter(t => t && typeof t.ref === 'string') : [] } catch { return [] }
}
let tabs = read(KEY)
let closed = read(CLOSED)
const subs = new Set<() => void>()
function set(nextTabs: IssueTab[], nextClosed = closed) {
  tabs = nextTabs
  closed = nextClosed.slice(0, 20)
  localStorage.setItem(KEY, JSON.stringify(tabs))
  localStorage.setItem(CLOSED, JSON.stringify(closed))
  subs.forEach(f => f())
}
// another window of the app changed them
window.addEventListener('storage', e => { if (e.key === KEY || e.key === CLOSED) { tabs = read(KEY); closed = read(CLOSED); subs.forEach(f => f()) } })

const subscribe = (f: () => void) => { subs.add(f); return () => { subs.delete(f) } }
export const useIssueTabs = () => useSyncExternalStore(subscribe, () => tabs)
export const useClosedTabs = () => useSyncExternalStore(subscribe, () => closed)
const norm = (ref: string) => decodeURIComponent(ref).toUpperCase()

/** An issue was opened: its tab is added (or its title, status and sticky note brought up to date). */
export function openTab(ref: string, title: string, type?: StateType, note?: IssueTab['note']) {
  const r = norm(ref)
  const cur = tabs.find(t => t.ref === r)
  note = note ? { body: note.body, color: note.color } : null
  if (cur && cur.title === title && cur.type === type && JSON.stringify(cur.note || null) === JSON.stringify(note)) return
  set(cur ? tabs.map(t => t.ref === r ? { ...t, title, type, note } : t) : [...tabs, { ref: r, title, type, note }], closed.filter(t => t.ref !== r))
}

/** Issues the app just read. A tab whose issue reads differently now (its
 *  project got ticket letters, or it moved to another project) follows: the
 *  number is the team's, so the same team and number is the same issue. The
 *  tab keeps its place and its side panel. */
export function tabsFollow(list: ({ identifier: string; team_id: number } | null | undefined)[]) {
  if (!tabs.length && !closed.length) return
  const now = new Map<string, string>() // "team#number" → how it reads now
  for (const i of list) {
    if (!i?.identifier || !i.team_id) continue
    const to = i.identifier.toUpperCase()
    now.set(`${i.team_id}#${to.slice(to.lastIndexOf('-') + 1)}`, to)
  }
  let changed = false
  const follow = (all: IssueTab[]) => {
    const out: IssueTab[] = []
    for (const t of all) {
      const at = t.ref.lastIndexOf('-')
      const team = prefixTeam.get(t.ref.slice(0, at))
      const to = team ? now.get(`${team}#${t.ref.slice(at + 1)}`) : undefined
      if (!to || to === t.ref) { out.push(t); continue }
      changed = true
      if (!all.some(x => x.ref === to)) out.push({ ...t, ref: to }) // (already open under the new name: the old tab goes)
    }
    return out
  }
  const nextTabs = follow(tabs), nextClosed = follow(closed)
  if (changed) set(nextTabs, nextClosed)
}
// what an identifier can start with, and whose it is: a team's key and its projects' letters
let prefixTeam = new Map<string, number>()
export function setTabPrefixes(teams: { id: number; key: string; letters?: { letters: string }[] }[]) {
  prefixTeam = new Map(teams.flatMap(t => [t.key, ...(t.letters || []).map(l => l.letters)].map(p => [p.toUpperCase(), t.id] as [string, number])))
}

/** The issue's tab, if it has one (its title and status, before it loads). */
export const tabOf = (ref: string): IssueTab | undefined => tabs.find(t => t.ref === norm(ref))

/** The tab's side panel: its tabs (conversations, notes) and which one shows. */
export function tabDocks(ref: string): { docks: DockTabSaved[]; active: number } {
  const t = tabs.find(x => x.ref === norm(ref))
  if (!t) return { docks: [], active: 0 }
  if (t.docks) return { docks: t.docks, active: t.dockActive || 0 }
  return { docks: t.dock ? [{ kind: 'ai', url: t.dock.url, title: t.dock.title }] : [], active: 0 } // saved before the panel had tabs
}
export function setTabDocks(ref: string, docks: DockTabSaved[], active: number) {
  const r = norm(ref)
  const cur = tabs.find(t => t.ref === r)
  if (!cur || (JSON.stringify(cur.docks) === JSON.stringify(docks) && (cur.dockActive || 0) === active && !cur.dock)) return
  set(tabs.map(t => t.ref === r ? { ...t, dock: undefined, docks, dockActive: active } : t))
}

/** Closes tabs; the closed ones can be reopened (most recent first). */
export function closeTabs(refs: string[]) {
  const gone = tabs.filter(t => refs.includes(t.ref))
  set(tabs.filter(t => !refs.includes(t.ref)), [...gone.reverse(), ...closed.filter(c => !refs.includes(c.ref))])
}

/** Brings a closed tab back as it was (its side panel too); the most recently closed one when no ref is given. Its ref, or '' if there's none. */
export function reopenTab(ref?: string): string {
  const t = ref ? closed.find(c => c.ref === ref) : closed[0]
  if (!t) return ''
  set(tabs.some(x => x.ref === t.ref) ? tabs : [...tabs, t], closed.filter(c => c.ref !== t.ref))
  return t.ref
}

export function moveTab(ref: string, before: string) {
  if (ref === before) return
  const tab = tabs.find(t => t.ref === ref)
  if (!tab) return
  const rest = tabs.filter(t => t.ref !== ref)
  const i = rest.findIndex(t => t.ref === before)
  rest.splice(i < 0 ? rest.length : i, 0, tab)
  set(rest)
}
