"use client";

import { useState } from "react";
import type { Action, ActionRequest, GPUState, GPUStatus, Node, NodeLevel, NodeState } from "@/lib/types";
import { duration, gib, power } from "@/lib/format";
import { ACTION, ConfirmAction, RecentActions } from "./Actions";

const NODE_STATE: Record<NodeState, string> = {
  active: "Active",
  idle: "All GPUs idle",
  offline: "Offline",
};

const LEVEL: Record<NodeLevel, string> = {
  active: "Working",
  warm: "Ready: kept on for the next job",
  light: "Could be unloaded",
  deep: "Could sleep",
};

const GPU_STATE: Record<GPUState, string> = { busy: "Busy", cooling: "Cooling", idle: "Idle" };

// Each state has its own shape, so it does not rely on colour. The word is always next to it.
function Mark({ state }: { state: GPUState | NodeState }) {
  return <span aria-hidden="true" className={`mark mark-${state}`} />;
}

interface Props {
  nodes: Node[];
  actionsAllowed: boolean;
  wakeSec: number;
  actions: Action[];
  onSent: () => void;
}

export default function Nodes({ nodes, actionsAllowed, wakeSec, actions, onSent }: Props) {
  // Held here, not in a node's table, so a refresh never closes the dialog.
  const [pending, setPending] = useState<ActionRequest | null>(null);
  return (
    <section aria-labelledby="nodes-h">
      <h2 id="nodes-h">Nodes</h2>
      <p className="note">
        Busy: 5 % utilisation or more. Cooling: below 5 %, not yet long enough to count. Idle: below 5 %
        for the whole waiting period.
      </p>
      {nodes.map((n) => (
        <NodeTable key={n.name} node={n} onAct={actionsAllowed ? setPending : undefined} />
      ))}
      <RecentActions items={actions} />
      {pending && (
        <ConfirmAction request={pending} wakeSec={wakeSec} onSent={onSent} onClose={() => setPending(null)} />
      )}
    </section>
  );
}

function NodeTable({ node, onAct }: { node: Node; onAct?: (request: ActionRequest) => void }) {
  const offline = node.state === "offline";
  const kind = offline ? "wake" : node.level === "deep" ? "sleep" : null;
  const gpus = node.gpus ?? [];
  // Roles are explicit because the narrow layout changes the CSS display of the table.
  return (
    <div className={offline ? "node offline" : "node"}>
      <div className="node-head">
        <h3>{node.name}</h3>
        <div className="node-state">
          <p>
            <Mark state={node.state} />
            {(!offline && node.level && LEVEL[node.level]) || (NODE_STATE[node.state] ?? node.state)}
            {offline && ", showing the last reading"}
          </p>
          {onAct && kind && (
            <button
              type="button"
              aria-label={`${ACTION[kind]}: ${node.name}`}
              onClick={() => onAct({ node: node.name, kind })}
            >
              {ACTION[kind]}
            </button>
          )}
        </div>
      </div>
      <table role="table" aria-label={`GPUs of ${node.name}`}>
        <thead role="rowgroup">
          <tr role="row">
            {["GPU", "State", "Utilisation", "Memory", "Temp.", "Power"].map((h) => (
              <th key={h} role="columnheader" scope="col">
                {h}
              </th>
            ))}
          </tr>
        </thead>
        <tbody role="rowgroup">
          {gpus.map((g) => (
            <Row key={g.uuid || g.index} g={g} offline={offline} />
          ))}
        </tbody>
      </table>
    </div>
  );
}

function Row({ g, offline }: { g: GPUStatus; offline: boolean }) {
  return (
    <tr role="row">
      <td role="cell" className="c-gpu">
        <span className="index">{g.index}</span> <span className="model">{g.name}</span>
        {!offline && (g.team || g.jobID) && (
          <span className="job" title={g.jobID ? `Job ${g.jobID}` : undefined}>
            <small>{[g.team, g.jobID && `job ${g.jobID}`].filter(Boolean).join(", ")}</small>
          </span>
        )}
      </td>
      <td role="cell" className="c-state">
        {offline ? (
          "Unknown"
        ) : (
          <>
            <Mark state={g.state} />
            {GPU_STATE[g.state] ?? g.state}
            {g.state !== "busy" && g.idleSinceSec > 0 && <small> {duration(g.idleSinceSec)}</small>}
          </>
        )}
      </td>
      <td role="cell" data-label="Utilisation" className="c-util">
        <span className="value">{Math.round(g.utilPct)} %</span>
        <span className="bar" aria-hidden="true">
          <span style={{ width: `${Math.max(0, Math.min(100, g.utilPct))}%` }} />
        </span>
      </td>
      <td role="cell" data-label="Memory">
        {gib(g.memUsedMiB)} / {gib(g.memTotalMiB)} GiB
      </td>
      <td role="cell" data-label="Temp.">
        {Math.round(g.tempC)} °C
      </td>
      <td role="cell" data-label="Power">
        {power(g.powerW)}
        {g.powerLimitW > 0 && <small> of {power(g.powerLimitW)}</small>}
      </td>
    </tr>
  );
}
