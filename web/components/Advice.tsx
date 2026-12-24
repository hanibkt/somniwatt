"use client";

import { useRef, useState } from "react";
import type { Recommendation, RecType } from "@/lib/types";
import { money, power } from "@/lib/format";

const KIND: Record<RecType, string> = {
  power_cap: "Limit power",
  node_sleep: "Sleep node",
  place_here: "Place new jobs",
  keep_awake: "Keep awake",
  free_job: "Unused job GPUs",
  only_node: "Last ready node",
  unload: "Unload model",
};

interface Props {
  items: Recommendation[];
  currency: string;
  actionsAllowed: boolean;
}

export default function Advice({ items, currency, actionsAllowed }: Props) {
  return (
    <section aria-labelledby="advice-h">
      <h2 id="advice-h">Advice</h2>
      <p className="note">
        {actionsAllowed
          ? "Suggestions only. SomniWatt acts only when you approve, and never runs these commands."
          : "Suggestions only. SomniWatt does not act on any machine."}
      </p>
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
                {r.do && <p className="do">Next step: {r.do}</p>}
                {r.caution && <p className="caution">Caution: {r.caution}</p>}
                {r.command && <Command text={r.command} />}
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

function Command({ text }: { text: string }) {
  const code = useRef<HTMLElement>(null);
  const [label, setLabel] = useState("Copy");

  async function copy() {
    try {
      // navigator.clipboard is missing on plain http; that lands in the catch too.
      await navigator.clipboard.writeText(text);
      setLabel("Copied");
    } catch {
      if (code.current) window.getSelection()?.selectAllChildren(code.current);
      setLabel("Selected, copy it");
    }
    setTimeout(() => setLabel("Copy"), 3000);
  }

  return (
    <div className="command">
      <code ref={code} tabIndex={0}>
        {text}
      </code>
      <button type="button" onClick={copy} aria-live="polite">
        {label}
      </button>
    </div>
  );
}
