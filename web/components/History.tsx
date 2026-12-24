import type { Point } from "@/lib/types";
import { power } from "@/lib/format";
import LineChart from "./LineChart";

export default function History({ points }: { points: Point[] }) {
  const times = points.map((p) => Date.parse(p.time));
  return (
    <section aria-labelledby="history-h">
      <h2 id="history-h">Last 60 minutes</h2>
      {points.length < 2 ? (
        <p className="placeholder">The chart appears after a few samples.</p>
      ) : (
        <div className="charts">
          <LineChart
            title="Average utilisation"
            times={times}
            values={points.map((p) => p.avgUtilPct)}
            max={100}
            format={(v) => `${Math.round(v)} %`}
            detail={(i) => `${points[i].idleGPUs} idle GPUs`}
          />
          <LineChart
            title="Power draw"
            times={times}
            values={points.map((p) => p.powerW)}
            format={power}
          />
        </div>
      )}
    </section>
  );
}
