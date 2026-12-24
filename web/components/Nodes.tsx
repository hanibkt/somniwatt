import type { GPUState, GPUStatus, Node, NodeState } from "@/lib/types";
import { duration, gib, power } from "@/lib/format";

const NODE_STATE: Record<NodeState, string> = {
  active: "Active",
  idle: "All GPUs idle",
  offline: "Offline",
};

const GPU_STATE: Record<GPUState, string> = { busy: "Busy", cooling: "Cooling", idle: "Idle" };

// Each state has its own shape, so it does not rely on colour. The word is always next to it.
function Mark({ state }: { state: GPUState | NodeState }) {
  return <span aria-hidden="true" className={`mark mark-${state}`} />;
}

export default function Nodes({ nodes }: { nodes: Node[] }) {
  return (
    <section aria-labelledby="nodes-h">
      <h2 id="nodes-h">Nodes</h2>
      <p className="note">
        Busy: 5 % utilisation or more. Cooling: below 5 %, not yet long enough to count. Idle: below 5 %
        for the whole waiting period.
      </p>
      {nodes.map((n) => (
        <NodeTable key={n.name} node={n} />
      ))}
    </section>
  );
}

function NodeTable({ node }: { node: Node }) {
  const offline = node.state === "offline";
  const gpus = node.gpus ?? [];
  // Roles are explicit because the narrow layout changes the CSS display of the table.
  return (
    <div className={offline ? "node offline" : "node"}>
      <div className="node-head">
        <h3>{node.name}</h3>
        <p>
          <Mark state={node.state} />
          {NODE_STATE[node.state] ?? node.state}
          {offline && ", showing the last reading"}
        </p>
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
