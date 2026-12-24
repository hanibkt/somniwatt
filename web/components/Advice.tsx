import type { Recommendation, RecType } from "@/lib/types";
import { money, power } from "@/lib/format";

const KIND: Record<RecType, string> = {
  power_cap: "Limit power",
  node_sleep: "Sleep node",
  place_here: "Place new jobs",
  keep_awake: "Keep awake",
};

export default function Advice({ items, currency }: { items: Recommendation[]; currency: string }) {
  return (
    <section aria-labelledby="advice-h">
      <h2 id="advice-h">Advice</h2>
      <p className="note">Suggestions only. SomniWatt does not act on any machine.</p>
      {items.length === 0 ? (
        <p className="placeholder">Nothing to suggest right now.</p>
      ) : (
        <ul className="advice">
          {items.map((r) => (
            <li key={r.id}>
              <p className="kind">{KIND[r.type] ?? r.type}</p>
              <div>
                <h3>{r.title}</h3>
                <p>{r.reason}</p>
              </div>
              {(r.estSavingPerHour > 0 || r.estSavingW > 0) && (
                <p className="saving">
                  {r.estSavingPerHour > 0 && <span>{money(r.estSavingPerHour, currency)} / h</span>}
                  {r.estSavingW > 0 && <span>{power(r.estSavingW)}</span>}
                  <small>estimated saving</small>
                </p>
              )}
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}
