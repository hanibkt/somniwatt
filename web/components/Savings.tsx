import type { Savings as Data, Scenario } from "@/lib/types";
import { duration, hours, money } from "@/lib/format";

const NAME: Record<Scenario["name"], string> = {
  cautious: "Cautious",
  balanced: "Balanced",
  maximum: "Maximum",
};

const DAY = 86400;

const times = (n: number) => (n === 1 ? "once" : n === 2 ? "twice" : `${n} times`);

function lead(s: Data, b: Scenario, currency: string): string {
  const period =
    s.observedSec >= 0.95 * s.days * DAY
      ? `Over the last ${s.days} days`
      : `In the ${duration(s.observedSec)} observed`;
  if (b.freedGPUHours <= 0) return `${period}, sleeping idle machines would have freed no GPU hours.`;
  const freed = hours(b.freedGPUHours);
  const waited =
    b.delayed > 0
      ? `Work would have waited ${times(b.delayed)}, ${duration(b.longestWaitSec)} at most.`
      : "No work would have waited.";
  return `${period}, sleeping idle machines would have freed ${freed} GPU ${freed === "1" ? "hour" : "hours"}, worth ${money(b.value, currency)}. ${waited}`;
}

// "What if": sleep policies replayed on past data. Nothing here was done to a machine.
export default function Savings({ savings, currency }: { savings: Data | null; currency: string }) {
  const scenarios = savings?.scenarios ?? [];
  const balanced = scenarios.find((s) => s.name === "balanced");
  if (!savings) return null;

  return (
    <section aria-labelledby="savings-h">
      <h2 id="savings-h">What if idle machines had slept</h2>
      {!balanced || savings.observedSec <= 0 ? (
        <p className="placeholder">Not enough data yet.</p>
      ) : (
        <>
          <p className="lead">{lead(savings, balanced, currency)}</p>
          {savings.observedSec < DAY && (
            <p className="note">Early result: less than 24 hours of data so far.</p>
          )}
          <table role="table" className="data" aria-label="Sleep policies compared">
            <thead role="rowgroup">
              <tr role="row">
                {["Policy", "Sleep after", "Machines kept ready", "GPU hours freed", "Worth", "Work that waited"].map(
                  (h) => (
                    <th key={h} role="columnheader" scope="col">
                      {h}
                    </th>
                  ),
                )}
              </tr>
            </thead>
            <tbody role="rowgroup">
              {scenarios.map((s) => (
                <tr role="row" key={s.name}>
                  <th role="rowheader" scope="row">
                    {NAME[s.name] ?? s.name}
                  </th>
                  <td role="cell" data-label="Sleep after">
                    {duration(s.sleepAfterMin * 60)}
                  </td>
                  <td role="cell" data-label="Machines kept ready">
                    {s.warmNodes}
                  </td>
                  <td role="cell" data-label="GPU hours freed">
                    {hours(s.freedGPUHours)}
                  </td>
                  <td role="cell" data-label="Worth">
                    {money(s.value, currency)}
                  </td>
                  <td role="cell" data-label="Work that waited">
                    {s.delayed > 0 ? (
                      <>
                        {times(s.delayed)}
                        <small className="source">{duration(s.longestWaitSec)} at most</small>
                      </>
                    ) : (
                      "Never"
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
          <p className="note">
            Replayed from your real past data. The worth counts only if freed hours are sold or used. Waking a
            machine is assumed to take {duration(savings.wakeSec)}.
          </p>
        </>
      )}
    </section>
  );
}
