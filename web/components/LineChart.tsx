"use client";

import { useEffect, useRef, useState } from "react";
import { clock } from "@/lib/format";

const H = 160;
const PAD = { top: 8, right: 2, bottom: 22, left: 56 };

// Round the axis top up to 1, 2, 2.5 or 5 times a power of ten.
function niceMax(v: number): number {
  if (v <= 0) return 1;
  const p = 10 ** Math.floor(Math.log10(v));
  return ([1, 2, 2.5, 5, 10].find((s) => s * p >= v) ?? 10) * p;
}

interface Props {
  title: string;
  times: number[];
  values: number[];
  max?: number;
  format: (v: number) => string;
  detail?: (i: number) => string;
}

export default function LineChart({ title, times, values, max, format, detail }: Props) {
  const box = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(600);
  // Selection is kept as a time so it stays on the same moment across refreshes.
  const [picked, setPicked] = useState<number | null>(null);

  useEffect(() => {
    if (!box.current) return;
    const ro = new ResizeObserver(([e]) => setWidth(Math.max(200, e.contentRect.width)));
    ro.observe(box.current);
    return () => ro.disconnect();
  }, []);

  const last = values.length - 1;
  const top = max ?? niceMax(Math.max(...values));
  const t0 = times[0];
  const span = times[last] - t0 || 1;
  const plotW = width - PAD.left - PAD.right;
  const plotH = H - PAD.top - PAD.bottom;
  const x = (t: number) => PAD.left + ((t - t0) / span) * plotW;
  const y = (v: number) => PAD.top + plotH - (Math.min(v, top) / top) * plotH;
  const line = values.map((v, i) => `${i ? "L" : "M"}${x(times[i]).toFixed(1)} ${y(v).toFixed(1)}`).join("");

  function nearest(t: number): number {
    let best = 0;
    for (let i = 1; i < times.length; i++) if (Math.abs(times[i] - t) < Math.abs(times[best] - t)) best = i;
    return best;
  }

  const i = picked === null ? last : nearest(picked);
  const readout = `${format(values[i])} at ${clock(times[i])}${detail ? `, ${detail(i)}` : ""}`;

  function onKeyDown(e: React.KeyboardEvent) {
    const step = e.shiftKey ? 12 : 1;
    const next =
      e.key === "ArrowLeft" ? i - step
      : e.key === "ArrowRight" ? i + step
      : e.key === "Home" ? 0
      : e.key === "End" ? last
      : null;
    if (e.key === "Escape") return setPicked(null);
    if (next === null) return;
    e.preventDefault();
    setPicked(times[Math.max(0, Math.min(last, next))]);
  }

  return (
    <figure className="chart">
      <figcaption>
        <span>{title}</span>
        <span className="readout">{readout}</span>
      </figcaption>
      <div
        ref={box}
        className="plot"
        tabIndex={0}
        role="slider"
        aria-label={`${title} over time. Use arrow keys to read values.`}
        aria-valuemin={0}
        aria-valuemax={last}
        aria-valuenow={i}
        aria-valuetext={readout}
        onKeyDown={onKeyDown}
        onBlur={() => setPicked(null)}
        onPointerLeave={() => setPicked(null)}
        onPointerMove={pick}
        onPointerDown={pick}
      >
        <svg width={width} height={H} aria-hidden="true">
          {[0, 0.5, 1].map((f) => (
            <g key={f}>
              <line className="grid" x1={PAD.left} x2={width - PAD.right} y1={y(top * f)} y2={y(top * f)} />
              <text x={PAD.left - 8} y={y(top * f) + 4} textAnchor="end">
                {format(top * f)}
              </text>
            </g>
          ))}
          <text x={PAD.left} y={H - 4}>{clock(t0)}</text>
          <text x={width - PAD.right} y={H - 4} textAnchor="end">{clock(times[last])}</text>
          <path className="series" d={line} />
          {picked !== null && (
            <line className="cursor" x1={x(times[i])} x2={x(times[i])} y1={PAD.top} y2={PAD.top + plotH} />
          )}
          <circle className="dot" cx={x(times[i])} cy={y(values[i])} r={3.5} />
        </svg>
      </div>
    </figure>
  );

  function pick(e: React.PointerEvent) {
    const left = e.currentTarget.getBoundingClientRect().left;
    const t = t0 + ((e.clientX - left - PAD.left) / plotW) * span;
    setPicked(times[nearest(t)]);
  }
}
