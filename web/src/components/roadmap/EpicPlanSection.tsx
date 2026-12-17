// The plan on an epic's page: start, target launch, Done when, the handover
// worked back from the launch, and the testing flow's sign-offs.
import React from 'react'
import { Link } from 'react-router-dom'
import '../../styles/roadmap.css'
import { Icon } from '../icons'
import type { EpicPlan } from '../../lib/roadmap'
import { EpicPlanBox } from './EpicPlanBox'

export function EpicPlanSection({ plan, today, onChanged }: { plan: EpicPlan; today: string; onChanged: (p: EpicPlan | null) => void }) {
  return (
    <section className="ip-sec ip-epic-plan" aria-label="Plan">
      <div className="ip-sec-head">
        <h3>Plan</h3>
        <span className="spacer" />
        <Link className="btn ghost sm" to={`/roadmap?view=timeline&epic=${plan.id}`}><Icon name="route" size={14} />On the roadmap</Link>
      </div>
      <div className="ip-plan-body"><EpicPlanBox plan={plan} today={today} onChanged={onChanged} /></div>
    </section>
  )
}
