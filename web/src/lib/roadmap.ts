// The Roadmap plans epics: start date, target launch date, Done when, and the
// testing flow per feature (Build → AI testing → Handover → User testing →
// Launched) moved on by sign-offs. Target handover = launch − testing days.
import { api, V1 } from './api'
import { addDays, diffDays, dayOf, parse } from './dates'

export type Step = 'build' | 'ai_testing' | 'handover' | 'user_testing' | 'launch'
export type Phase = 'build' | 'ai_testing' | 'handover' | 'user_testing' | 'launched'
export type Stage = 'no_dates' | 'not_started' | Phase
export type Risk = '' | 'late' | 'handover_late' | 'behind'
export interface SignOff { at: string; by: number | null }

/** An epic as the Roadmap shows it (GET /roadmap, and epic_plan on an epic's page). */
export interface EpicPlan {
  id: number; identifier: string; title: string; team_id: number; project_id: number | null; assignee_id: number | null
  state_id: number; state_type: string; open: number; in_progress: number; done: number
  start_date: string; launch_date: string; handover_date: string; done_when: string; test_days: number
  sign_offs: Partial<Record<Step, SignOff>>
  phase: Phase; stage: Stage; ready: boolean; next: Step | ''; risk: Risk
  days_left: number | null; testing_day: number; testing_until: string; testers: number[]
  can_sign: boolean; can_edit: boolean
  /** false: goes without user testing (no handover call, test_days 0); Launch follows AI testing (ATH-975). Missing on older servers = on. */
  user_testing?: boolean
  /** what it lacks of what every epic has (older epics; new ones can't miss anything) */
  missing?: string[]
  /** its done issues by their newest UI test (teams that run UI tests) */
  ui_tests?: { passed: number; look: number; failed: number; not_run: number }
}
export interface RoadmapData { today: string; epics: EpicPlan[] }

export const STEPS: Step[] = ['build', 'ai_testing', 'handover', 'user_testing', 'launch']
export const STEP_LABEL: Record<Step, string> = { build: 'Build', ai_testing: 'AI testing', handover: 'Handover call', user_testing: 'User testing', launch: 'Launch' }
/** What signing a step off says. */
export const STEP_DO: Record<Step, string> = { build: 'Sign off build', ai_testing: 'Sign off AI testing', handover: 'Handover call done', user_testing: 'Sign off user testing', launch: 'Launch' }
export const STEP_WHO: Record<Step, string> = { build: 'Engineer', ai_testing: 'Engineer', handover: 'Engineer and testers', user_testing: 'User testers', launch: 'Owner' }

export const STAGES: Stage[] = ['no_dates', 'not_started', 'build', 'ai_testing', 'handover', 'user_testing', 'launched']
export const STAGE_LABEL: Record<Stage, string> = { no_dates: 'No dates', not_started: 'Not started', build: 'Build', ai_testing: 'AI testing', handover: 'Handover', user_testing: 'User testing', launched: 'Launched' }
export const STAGE_COLOR: Record<Stage, string> = { no_dates: '#9aa0ad', not_started: '#9aa0ad', build: '#5865e0', ai_testing: '#8a52d8', handover: '#e0a33a', user_testing: '#1f857d', launched: '#4cb782' }
export const RISK_LABEL: Record<Exclude<Risk, ''>, string> = { late: 'Late', handover_late: 'Handover overdue', behind: 'Behind plan' }

export const loadRoadmap = (team?: string) => api.get<RoadmapData>(`${V1}/roadmap${team ? `?team=${encodeURIComponent(team)}` : ''}`)
export const savePlan = (id: number, body: { start_date?: string; launch_date?: string; done_when?: string; sign_off?: Step; undo_sign_off?: Step; user_testing?: boolean }) =>
  api.put<{ plan: EpicPlan | null }>(`${V1}/issues/${id}/plan`, body)

export const total = (e: EpicPlan) => e.open + e.in_progress + e.done
export const pct = (n: number, of: number) => (of ? Math.round((n / of) * 1000) / 10 : 0)

/** The handover for a launch date (launch − testing days; 0 days = no user testing: the launch itself). */
export const handoverOf = (launch: string, testDays: number) => (!launch ? '' : testDays === 0 ? launch : addDays(launch, -(testDays || 7)))

/** Whether the epic goes through user testing (older servers don't say: yes). */
export const testsWithUsers = (e: Pick<EpicPlan, 'user_testing'>) => e.user_testing !== false

/** The sign-offs this epic goes through: without user testing, Launch follows AI testing. */
export const stepsOf = (e: Pick<EpicPlan, 'user_testing'>): Step[] => testsWithUsers(e) ? STEPS : STEPS.filter(s => s !== 'handover' && s !== 'user_testing')

/** The step that was signed off last. */
export function lastSigned(e: EpicPlan): Step | '' {
  let last: Step | '' = ''
  for (const s of STEPS) if (e.sign_offs[s]) last = s
  return last
}

/** The plan worked back from the target launch date (newest first, as the mockup reads). */
export interface PlanLine { kind: 'milestone' | 'phase'; label: string; sub: string; date: string; color: string; input?: boolean; now?: boolean }
export function planLines(e: Pick<EpicPlan, 'start_date' | 'launch_date' | 'test_days' | 'user_testing'>, today: string, fmt: (d: string) => string): PlanLine[] {
  if (!e.launch_date) return []
  const L = e.launch_date, h = handoverOf(L, e.test_days), s = e.start_date
  const rng = (a: string, b: string) => `${fmt(a)} – ${fmt(addDays(b, -1))}`
  if (!testsWithUsers(e)) { // no user testing: build & AI testing run up to the launch
    const out: PlanLine[] = [{ kind: 'milestone', label: 'Target launch date', sub: 'Outcome goes live · no user testing', date: fmt(L), color: 'var(--rm-launch)', input: true }]
    if (s) {
      const days = diffDays(L, s)
      out.push({ kind: 'phase', label: 'Build & AI testing rounds', sub: `Auto · start date → launch · ${days} day${days === 1 ? '' : 's'}`, date: rng(s, L), color: STAGE_COLOR.build, now: today >= s && today < L })
      out.push({ kind: 'milestone', label: 'Start date', sub: 'Build & AI testing kicks off', date: fmt(s), color: '#9aa0ad', input: true })
    }
    return out
  }
  const out: PlanLine[] = [
    { kind: 'milestone', label: 'Target launch date', sub: 'Outcome goes live', date: fmt(L), color: 'var(--rm-launch)', input: true },
    { kind: 'phase', label: 'User testing', sub: `Auto · last ${e.test_days} days`, date: rng(h, L), color: STAGE_COLOR.user_testing, now: today >= h && today < L },
    { kind: 'milestone', label: 'Target handover', sub: `Auto · target launch date − ${e.test_days} days`, date: fmt(h), color: STAGE_COLOR.handover },
  ]
  if (s) {
    const days = diffDays(h, s)
    out.push({ kind: 'phase', label: 'Build & AI testing rounds', sub: `Auto · start date → handover · ${days} day${days === 1 ? '' : 's'}`, date: rng(s, h), color: STAGE_COLOR.build, now: today >= s && today < h })
    out.push({ kind: 'milestone', label: 'Start date', sub: 'Build & AI testing kicks off', date: fmt(s), color: '#9aa0ad', input: true })
  }
  return out
}

/** Month and quarter keys a date falls in ("2027-01", "2027-Q1"). */
export const monthKey = (d: string) => d.slice(0, 7)
export const quarterKey = (d: string) => `${d.slice(0, 4)}-Q${Math.floor((parse(dayOf(d)).getMonth()) / 3) + 1}`
/** An epic belongs to a month or quarter ("2027-01", "2027-Q1") by its target launch date. */
export function inPeriod(e: EpicPlan, key: string): boolean {
  if (!e.launch_date) return false
  return /^\d{4}-Q[1-4]$/.test(key) ? quarterKey(e.launch_date) === key : monthKey(e.launch_date) === key
}
