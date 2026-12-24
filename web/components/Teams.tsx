import type { Overview, TeamUsage } from "@/lib/types";
import { hours, money } from "@/lib/format";

interface Props {
  slurm: Overview["slurm"];
  items: TeamUsage[];
  currency: string;
}

export default function Teams({ slurm, items, currency }: Props) {
  if (!slurm || slurm === "off" || (items.length === 0 && slurm !== "error")) return null;
  return (
    <section aria-labelledby="teams-h">
      <h2 id="teams-h">Teams, last 30 days</h2>
      {slurm === "error" && (
        <p className="notice" role="status">
          Jobs cannot be read from Slurm right now.
        </p>
      )}
      {items.length > 0 && (
        <table role="table" className="data" aria-labelledby="teams-h">
          <thead role="rowgroup">
            <tr role="row">
              {["Team", "GPU hours", "Unused hours", "Cost of unused"].map((h) => (
                <th key={h} role="columnheader" scope="col">
                  {h}
                </th>
              ))}
            </tr>
          </thead>
          <tbody role="rowgroup">
            {items.map((t) => (
              <tr role="row" key={t.team}>
                <th role="rowheader" scope="row">
                  {t.team || "No account"}
                </th>
                <td role="cell" data-label="GPU hours">
                  {hours(t.gpuHours)}
                </td>
                <td role="cell" data-label="Unused hours">
                  {hours(t.idleGPUHours)}
                </td>
                <td role="cell" data-label="Cost of unused">
                  {money(t.idleCost, currency)}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </section>
  );
}
