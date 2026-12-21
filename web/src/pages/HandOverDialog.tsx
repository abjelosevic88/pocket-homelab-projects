import { useMemo, useState } from 'react'
import { Icon } from '../components/icons'
import { Modal, Spinner } from '../components/ui'
import { relDay, type EpicRef } from '../lib/releases'

interface Props {
  epics: EpicRef[]
  /** the user testers' first names, e.g. "Marie and Heidi" */
  testers: string
  testDays: number
  onClose: () => void
  onHandOver: (epic: EpicRef) => Promise<void>
}

const plural = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`

/** Hand a whole epic over to the user testers: pick it, see what goes, confirm. */
export default function HandOverDialog({ epics, testers, testDays, onClose, onHandOver }: Props) {
  const [q, setQ] = useState('')
  const [pick, setPick] = useState<number>(0)
  const [busy, setBusy] = useState(false)
  const query = q.trim().toLowerCase()
  const { ready, handed, empty } = useMemo(() => {
    // epics without user testing have nothing to hand over
    const match = (e: EpicRef) => !e.no_user_test && (!query || `${e.identifier} ${e.title}`.toLowerCase().includes(query))
    return {
      ready: epics.filter(e => !e.handed_over_at && (e.done || 0) > 0 && match(e)),
      handed: epics.filter(e => e.handed_over_at && match(e)),
      empty: epics.filter(e => !e.no_user_test && !e.handed_over_at && !(e.done || 0)).length,
    }
  }, [epics, query])
  const chosen = epics.find(e => e.id === pick)
  const go = async () => {
    if (!chosen) return
    setBusy(true)
    try { await onHandOver(chosen); onClose() } finally { setBusy(false) }
  }
  return <Modal title="Hand over an epic to user testing" onClose={onClose} className="handover-dialog" footer={<>
    <button type="button" className="btn" onClick={onClose}>Cancel</button>
    <button type="button" className="btn primary" disabled={!chosen || busy} onClick={go}>
      {busy && <Spinner size={12} />}{chosen ? `Hand over ${chosen.identifier}` : 'Hand over'}
    </button>
  </>}>
    <p className="muted small handover-intro">
      The epic’s done issues go to {testers}’s <strong>To test</strong> list now. Their {testDays} test days start for each issue when an engineer marks it tested.
    </p>
    <label className="rel-find handover-find"><Icon name="search" size={15} />
      <input type="search" value={q} onChange={e => setQ(e.target.value)} placeholder="Find an epic" aria-label="Find an epic" autoFocus />
    </label>
    <div className="handover-list" role="radiogroup" aria-label="Epics">
      {ready.map(e => <label key={e.id} className={`handover-epic ${pick === e.id ? 'on' : ''}`}>
        <input type="radio" name="handover-epic" checked={pick === e.id} onChange={() => setPick(e.id)} />
        <span className="handover-name"><span className="rel-id">{e.identifier}</span> {e.title}</span>
        <span className="handover-count">
          <strong>{plural(e.done || 0, 'done issue goes', 'done issues go')}</strong> to testing
          {(e.open || 0) > 0 && <span className="muted"> · {plural(e.open || 0, 'issue', 'issues')} still open</span>}
        </span>
      </label>)}
      {!ready.length && <p className="muted small">{query ? 'No epic with done issues matches.' : 'No epic has done issues waiting for a user test.'}</p>}
    </div>
    {handed.length > 0 && <div className="handover-done">
      <h4>Already in user testing</h4>
      {handed.map(e => <div key={e.id} className="muted small"><span className="rel-id">{e.identifier}</span> {e.title} · since {relDay(e.handed_over_at)}</div>)}
    </div>}
    {empty > 0 && !query && <p className="muted small">{plural(empty, 'epic has', 'epics have')} nothing done yet, so {empty === 1 ? 'it isn’t' : 'they aren’t'} listed.</p>}
  </Modal>
}
