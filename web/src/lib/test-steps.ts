// How to test an issue: the steps a user tester follows, written by Pocket AI
// from the issue and its pull requests or by a person
// (internal/server/test_steps.go).
import { api, V1 } from './api'

export interface TestSteps {
  issue_id: number
  /** Markdown; '' = none written yet (Pocket AI is at it, or a try failed) */
  body: string
  source: '' | 'ai' | 'person'
  written_at: string | null
  /** who asked Pocket AI for them, or who wrote them by hand */
  written_by: number | null
  state: '' | 'writing' | 'failed'
  error: string
  started_at: string | null
  /** Pocket AI asked for an OK in its conversation and stands still since then */
  waiting_since?: string | null
  /** that conversation; only for the person whose Pocket AI writes them */
  url?: string
  /** the writing started by itself (the issue went to the user testers) */
  auto: boolean
  asked_by: number | null
  note: string
}

type Answer = { test_steps: TestSteps | null }

export const getTestSteps = (ref: string | number) => api.get<Answer>(`${V1}/issues/${ref}/test-steps`).then(r => r.test_steps)
export const putTestSteps = (ref: string | number, body: string) => api.put<Answer>(`${V1}/issues/${ref}/test-steps`, { body }).then(r => r.test_steps)
export const writeTestSteps = (ref: string | number, note = '') => api.post<Answer>(`${V1}/issues/${ref}/test-steps/write`, { note }).then(r => r.test_steps)
export const stopTestSteps = (ref: string | number) => api.post<Answer>(`${V1}/issues/${ref}/test-steps/stop`).then(r => r.test_steps)

/** A team's choices: written by themselves when an issue goes to the user
 *  testers (as auto_by, who lends their Pocket AI), and what every test needs to know. */
export interface TeamTestSteps { auto: boolean; auto_by: number | null; auto_by_name: string; guide: string }

export const getTeamTestSteps = (team: string) => api.get<TeamTestSteps>(`${V1}/teams/${team}/test-steps`)
export const putTeamTestSteps = (team: string, body: { auto?: boolean; guide?: string }) => api.put<TeamTestSteps>(`${V1}/teams/${team}/test-steps`, body)
