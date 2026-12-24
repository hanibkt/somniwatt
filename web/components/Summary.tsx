import type { Overview } from "@/lib/types";
import { duration, power, usd } from "@/lib/format";

export default function Summary({ overview }: { overview: Overview }) {
  const t = overview.totals;
  return (
    <section aria-labelledby="summary-h" className="summary">
      <h2 id="summary-h" className="label">
        Money spent on idle GPUs (estimate)
      </h2>
      <p className="big">{usd(t.wastedUSD)}</p>
      <p className="note">
        Since the server started, {duration(t.observedSec)} observed (at most 24 h). At{" "}
        {usd(overview.gpuHourlyUSD)} per GPU hour. It is saved only if the idle machine is released or
        switched off.
      </p>

      <dl className="facts">
        <div>
          <dt>Idle cost now</dt>
          <dd>
            {usd(t.idleCostPerHourUSD)}
            <small> / hour, estimate</small>
          </dd>
        </div>
        <div>
          <dt>GPUs busy / idle</dt>
          <dd>
            {t.busy} <small>busy</small> {t.idle} <small>idle</small>
          </dd>
        </div>
        <div>
          <dt>Power draw now</dt>
          <dd>{power(t.powerW)}</dd>
        </div>
        <div>
          <dt>Idle energy</dt>
          <dd>
            {t.idleKWh.toFixed(2)}
            <small> kWh since start</small>
          </dd>
        </div>
      </dl>
      <p className="note">Totals count online nodes only.</p>
    </section>
  );
}
