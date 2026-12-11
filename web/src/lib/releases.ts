// Releases: tested / released / users told on an issue, who asked for it, and a
// team's release history (internal/server/releases.go).
import { api, V1 } from './api'

export type Requested = '' | 'client' | 'internal'

/** One issue on its way out. Roll-up: an issue with sub-issues is tested /
 *  released once all of them are (tested_from / released_from = 'sub-issues'). */
export interface ShipRow {
  id: number; identifier: string; title: string; state_id: number; state_type: string; state_name: string
  parent_id: number | null; assignee_id: number | null; project_id: number | null; project_name: string
  completed_at: string | null
  requested: Requested; client_id: number | null; client_name: string; requested_user: string
  tested_at: string | null; tested_by: number | null; tested_from?: string
  release_id: number | null; version: string; released_at: string | null; released_from?: string
  told_at: string | null; told_by: number | null
  sub_total: number; sub_tested: number; sub_released: number
  no_release: boolean; no_release_why: '' | 'ticked' | 'label'; prs: number; next: boolean
  /** live in this version already, with more of it merged since (next) */
  more_since: string
}

export interface ReleaseInfo {
  id: number; repo: string; version: string; url: string; published_at: string; imported: boolean; note: string
  slack_posted_at: string | null; slack_error: string
  issue_ids: number[]; told: number; parts: number; told_at: string | null; unlinked: number
}

/** A merged pull request and the team's issues it belongs to. */
export interface RelPR { number: number; title: string; branch: string; url: string; issue_ids: number[]; ignored: boolean }

export interface PendingRelease { repo: string; base: string; branch: string; at: string; error: string; prs: number; unlinked: RelPR[] }

export interface TeamClient { id: number; name: string; issues: number }

export interface ReleaseSettings { enabled: boolean; repo: string; slack_channel_id: number | null; announcers: number[]; since: string; branch: string; skip_labels: number[] }

export interface ReleasesView {
  settings: ReleaseSettings; can_tell: boolean; can_test: boolean; can_admin: boolean; slack_channel: string
  ready: ShipRow[]; next?: ShipRow[]; waiting: ShipRow[]; told: ShipRow[]; releases: ReleaseInfo[]; clients: TeamClient[]
  pending?: PendingRelease | null
}

export interface IssueRelease {
  enabled: boolean; can_tell: boolean; can_test: boolean; clients: TeamClient[]; ship: ShipRow; release_url?: string
}

export const getIssueRelease = (ref: string | number) => api.get<IssueRelease>(`${V1}/issues/${ref}/release`)
export const putIssueRelease = (ref: string | number, body: { tested?: boolean; told?: boolean; requested?: Requested; client_id?: number; requested_user?: string; no_release?: boolean }) =>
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
