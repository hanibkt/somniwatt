import type { Overview } from "@/lib/types";
import { duration, money, power } from "@/lib/format";

export default function Summary({ overview }: { overview: Overview }) {
  const t = overview.totals;
  const { carbon, flex } = overview;
  const typical = flex && flex.hours >= 24 ? flex.typicalW : 0;
  return (
    <section aria-labelledby="summary-h" className="summary">
      <h2 id="summary-h" className="label">
        Money spent on idle GPUs (estimate)
      </h2>
      <p className="big">{money(t.wastedCost, overview.currency)}</p>
      <p className="note">
        {duration(t.observedSec)} observed in the last 30 days. At {money(overview.gpuHourlyPrice, overview.currency)} per GPU hour. It is saved only if the idle machine is released or
        switched off.
      </p>

      <dl className="facts">
        <div>
          <dt>Idle cost now</dt>
          <dd>
            {money(t.idleCostPerHour, overview.currency)}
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
            <small> kWh, last 30 days</small>
          </dd>
        </div>
        {carbon && (
          <div>
            <dt>CO2 of idle energy</dt>
            <dd>
              {carbon.idleKg.toLocaleString("en-US", { maximumFractionDigits: carbon.idleKg < 10 ? 2 : 0 })}
              <small> kg, last 30 days, estimate</small>
              <small className="source">Source: {carbon.source}</small>
            </dd>
          </div>
        )}
        {flex && (flex.nowW > 0 || typical > 0) && (
          <div>
            <dt>Power that could be cut now</dt>
            <dd>
              {power(flex.nowW)}
              {typical > 0 && <small className="source">{power(typical)} or more in 9 of 10 observed hours</small>}
            </dd>
          </div>
        )}
      </dl>
      <p className="note">Busy, idle, power and cost now count online nodes only.</p>
      <p className="note">
        <a href="/v1/report?days=14" download>
          Download report
        </a>{" "}
        (last 14 days)
      </p>
    </section>
  );
}
