// Releases: tested / released / users told on an issue, who asked for it, and a
// team's release history (internal/server/releases.go).
import { api, V1 } from './api'

export type Requested = '' | 'client' | 'internal'

/** One issue on its way out. Roll-up: an issue with sub-issues is tested /
 *  released once all of them are (tested_from / released_from = 'sub-issues'). */
export interface ShipRow {
  /** it (or its epic) goes without user testing: the engineer's test is enough (ATH-975) */
  no_user_test?: boolean
  id: number; identifier: string; title: string; state_id: number; state_type: string; state_name: string
  parent_id: number | null; assignee_id: number | null; project_id: number | null; project_name: string
  completed_at: string | null
  requested: Requested; client_id: number | null; client_name: string; requested_user: string
  tested_at: string | null; tested_by: number | null; tested_from?: string
  /** its sub-issues that aren't done yet (nothing to test there yet) */
  sub_open?: { identifier: string; title: string; state_name: string }[]
  release_id: number | null; version: string; released_at: string | null; released_from?: string
  told_at: string | null; told_by: number | null
  sub_total: number; sub_tested: number; sub_released: number
  no_release: boolean; no_release_why: '' | 'ticked' | 'label'; prs: number; next: boolean
  /** live in this version already, with more of it merged since (next) */
  more_since: string
  epic_id?: number | null; epic_identifier?: string; epic_title?: string
  /** User tested (teams with user testers): the second tick, after the engineer's */
  user_tested_at?: string | null; user_tested_by?: number | null; user_tested_from?: string; sub_user_tested?: number
  /** Handed over to the user testers (itself, or with its epic: handed_from 'epic') */
  handed_over_at?: string | null; handed_over_by?: number | null; handed_from?: string
  /** 'checks': Engineer tested was ticked by its pull requests' passing checks */
  tested_ci?: string
  /** its feature flag: set by hand, found in its pull requests, or its issue's / epic's */
  flag_mode?: '' | 'set' | 'none'; flag?: string; flag_from?: '' | 'set' | 'none' | 'pr-said' | 'pr-none' | 'pr' | 'sub-issues' | 'issue' | 'epic'
  flag_state?: FlagState | null; flag_found?: string
  /** its newest finished UI test (shown only: it ticks nothing) */
  ui_test?: { deploy_id: number; outcome: 'passed' | 'look' | 'failed' | 'skipped'; label: string; reason: string; branch: string; finished_at: string }
  /** where its "How to test" stands: there, being written by Pocket AI, or a failed try (missing = none) */
  test_steps?: 'ready' | 'writing' | 'failed'
}

export type FlagValue = 'on' | 'off' | 'partial' | 'unset'

/** A feature flag's value per environment and what that adds up to. */
export interface FlagState {
  name: string; envs: Record<string, 'on' | 'off' | 'unset'>; dev: FlagValue; prod: FlagValue
  changed: Record<string, string>; behind_since?: string
}

/** An environment flags are read for. */
export interface FlagEnv { name: string; ref: string; files: string[]; prod: boolean }

export interface FlagsView {
  envs: (FlagEnv & { label?: string; read_ref: string; read_at: string; error: string })[]
  /** issues: all its issues (done or not); next: those in the next push */
  list: (FlagState & { issues: number[]; next?: number[] })[]
  /** issues not done yet that have a flag (the release lists don't hold them) */
  open?: OpenFlagIssue[]
}

export interface OpenFlagIssue {
  id: number; identifier: string; title: string; state_type: string; state_name: string; assignee_id: number | null
  epic_identifier?: string; epic_title?: string; flag: string; flag_from: ShipRow['flag_from']
}

/** How long an issue has waited for its user test. */
/** not_started: handed over before the engineer test; its days start at that test. */
export interface TestInfo { since: string; day: number; days: number; due_by: string; soon: boolean; late: boolean; not_started?: boolean }

/** An epic, with (on the Releases view) how many of its issues are done and not user tested, still open, and whether it is handed over. */
export interface EpicRef { id: number; identifier: string; title: string; done?: number; open?: number; handed_over_at?: string; /** goes without user testing (ATH-975) */ no_user_test?: boolean }

export interface ReleaseInfo {
  id: number; repo: string; version: string; url: string; published_at: string; imported: boolean; note: string
  slack_posted_at: string | null; slack_error: string
  issue_ids: number[]; told: number; parts: number; told_at: string | null; unlinked: number
}

/** A merged pull request and the team's issues it belongs to. */
export interface RelPR { number: number; title: string; branch: string; url: string; issue_ids: number[]; ignored: boolean }

export interface PendingRelease { repo: string; base: string; branch: string; at: string; error: string; prs: number; unlinked: RelPR[] }

export interface TeamClient { id: number; name: string; issues: number }

export interface ReleaseSettings {
  enabled: boolean; repo: string; slack_channel_id: number | null; announcers: number[]; since: string; branch: string; skip_labels: number[]
  testers?: number[]; test_days?: number; flag_envs?: FlagEnv[]; auto_tested?: boolean; test_email?: boolean
  /** page changes: the file the app's menu is written in ('' = not tracked) and who gives the OK (none = the admins) */
  page_file?: string; page_approvers?: number[]
}

/** A page of the app's menu, as read from its source. */
export interface MenuPage { id: string; label: string; path: string; section: string; internal: boolean; soon: boolean; who: 'everyone' | 'some' | 'admins'; why: string[] | null }

/** A page the next release adds, renames, moves, opens to others or removes. */
export interface PageChange {
  /** exactly this change: an OK counts only for it */
  print: string; label: string
  kinds: ('added' | 'removed' | 'renamed' | 'moved' | 'audience' | 'opened' | 'declared')[]
  now: MenuPage | null; was: MenuPage | null; replaces: string[]
  /** who sees it, as its pull request says */
  declared: '' | 'everyone' | 'admins'
  warnings: string[]
  prs: { number: number; title: string; url: string; issues: { identifier: string; title: string }[] }[]
  ok_by: number | null; ok_at: string
}
export interface PageChanges { file: string; base: string; branch: string; at: string; error: string; changes: PageChange[]; waiting: number; can_ok: boolean }
export const putPageOK = (team: string, print: string, ok: boolean) => api.post(`${V1}/teams/${team}/releases/pages/ok`, { print, ok })

/** An epic in user testing: its issues waiting for a user test (and how many of them are in the next push). */
export interface TestingEpic { id: number; identifier: string; title: string; waiting: number; next: number }

export interface ReleasesView {
  settings: ReleaseSettings; can_tell: boolean; can_test: boolean; can_admin: boolean; slack_channel: string
  ready: ShipRow[]; next?: ShipRow[]; waiting: ShipRow[]; told: ShipRow[]; releases: ReleaseInfo[]; clients: TeamClient[]
  pending?: PendingRelease | null
  can_user_test?: boolean
  flag_off?: ShipRow[]; to_test?: ShipRow[]; tests?: Record<string, TestInfo>
  next_untested?: number; next_in_user_test?: number
  epics?: EpicRef[]; flags?: FlagsView | null; testing_epics?: TestingEpic[]
  /** the instance has "How to test" (missing on an older connected one) */
  steps?: boolean
  /** the next release's page changes (missing = not tracked, or an older instance) */
  pages?: PageChanges | null
}

export interface IssueRelease {
  enabled: boolean; can_tell: boolean; can_test: boolean; clients: TeamClient[]; ship: ShipRow; release_url?: string
  user_testing?: boolean; can_user_test?: boolean; test_days?: number; flags_on?: boolean; flags?: string[]; test?: TestInfo
}

export const getIssueRelease = (ref: string | number) => api.get<IssueRelease>(`${V1}/issues/${ref}/release`)
export const putIssueRelease = (ref: string | number, body: { tested?: boolean; told?: boolean; requested?: Requested; client_id?: number; requested_user?: string; no_release?: boolean; user_tested?: boolean; flag_mode?: '' | 'set' | 'none'; flag?: string; handed_over?: boolean }) =>
  api.put<IssueRelease>(`${V1}/issues/${ref}/release`, body)
export const addClient = (team: string, name: string) => api.post<TeamClient>(`${V1}/teams/${team}/clients`, { name })

const MON = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec']

/** "8 Dec" (local day of a timestamp; with the year when not this year). */
export function relDay(ts: string | null | undefined): string {
  if (!ts) return ''
  const d = new Date(ts)
  if (isNaN(+d)) return ''
  return `${d.getDate()} ${MON[d.getMonth()]}${d.getFullYear() === new Date().getFullYear() ? '' : ` ${d.getFullYear()}`}`
}

/** "9 Dec 2026, 16:40". */
export function relDateTime(ts: string | null | undefined): string {
  if (!ts) return ''
  const d = new Date(ts)
  if (isNaN(+d)) return ''
  return `${d.getDate()} ${MON[d.getMonth()]} ${d.getFullYear()}, ${d.getHours()}:${String(d.getMinutes()).padStart(2, '0')}`
}

/** Who asked for it, in words: "VS&Co · PD-Sampling", "Internal", "". */
export function requestedLabel(x: Pick<ShipRow, 'requested' | 'client_name' | 'requested_user'>): string {
  if (x.requested === 'internal') return ['Internal', x.requested_user].filter(Boolean).join(' · ')
  if (x.requested === 'client') return [x.client_name || 'Client', x.requested_user].filter(Boolean).join(' · ')
  return ''
}

export const linkReleasePR = (team: string, repo: string, pr: RelPR, issue: string) =>
  api.post<{ issue: string; live_in: string }>(`${V1}/teams/${team}/prs/link`, { repo, number: pr.number, title: pr.title, branch: pr.branch, issue })
export const ignoreReleasePR = (team: string, repo: string, pr: RelPR, ignored: boolean) =>
  api.post(`${V1}/teams/${team}/prs/ignore`, { repo, number: pr.number, title: pr.title, branch: pr.branch, ignored })

/** "On", "Off", "On in VS production only"… for a flag in production. */
export function flagWord(v: FlagValue | undefined): string {
  return v === 'on' ? 'On' : v === 'off' ? 'Off' : v === 'partial' ? 'Partly on' : 'Missing (off)'
}

/** Where an issue's flag came from, in words. */
export function flagFromWords(from: ShipRow['flag_from']): string {
  switch (from) {
    case 'set': return 'set by hand'
    case 'pr-said': return 'named in its pull request (Feature flag: …)'
    case 'pr-none': return 'no flag (its pull request says so)'
    case 'pr': return 'found in its pull request'
    case 'sub-issues': return 'found in its sub-issues’ pull requests'
    case 'issue': return 'its parent issue’s flag'
    case 'epic': return 'its epic’s flag'
    case 'none': return 'no flag (set by hand)'
  }
  return ''
}

/** Whole days since a time. */
export function daysSince(ts: string | null | undefined): number {
  if (!ts) return 0
  const d = new Date(ts)
  return isNaN(+d) ? 0 : Math.max(0, Math.floor((Date.now() - +d) / 86400000))
}
