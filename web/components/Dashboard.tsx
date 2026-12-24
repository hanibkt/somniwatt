"use client";

import { useEffect, useState } from "react";
import type { Dashboard as Data, DashboardError } from "@/lib/types";
import { clock } from "@/lib/format";
import Summary from "./Summary";
import Advice from "./Advice";
import History from "./History";
import Nodes from "./Nodes";

const REFRESH_MS = 5000;

const ERRORS: Record<DashboardError, { title: string; help: string }> = {
  unreachable: {
    title: "Server unreachable",
    help: "Check that somniwatt-server is running and that SOMNIWATT_API_URL points to it.",
  },
  unauthorized: {
    title: "Server refused the token",
    help: "SOMNIWATT_TOKEN of the dashboard must match the one of the server.",
  },
  bad_response: {
    title: "Unexpected answer from the server",
    help: "Check that the server and the dashboard are both version 0.1.",
  },
};

export default function Dashboard() {
  const [data, setData] = useState<Data | null>(null);
  const [error, setError] = useState<DashboardError | null>(null);
  const [receivedAt, setReceivedAt] = useState<number | null>(null);

  useEffect(() => {
    let stopped = false;
    let timer: ReturnType<typeof setTimeout>;

    // The next request is scheduled after the previous one ends, so they never pile up.
    async function load() {
      try {
        const res = await fetch("/api/dashboard", {
          cache: "no-store",
          signal: AbortSignal.timeout(8000),
        });
        const body = await res.json();
        if (stopped) return;
        if (res.ok) {
          setData(body as Data);
          setReceivedAt(Date.now());
          setError(null);
        } else {
          setError((body.error as DashboardError) in ERRORS ? body.error : "bad_response");
        }
      } catch {
        if (!stopped) setError("unreachable");
      }
      if (!stopped) timer = setTimeout(load, REFRESH_MS);
    }

    load();
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  }, []);

  const nodes = data?.overview.nodes ?? [];

  return (
    <div className="page">
      <header className="top">
        <div>
          <span className="brand">SomniWatt</span> <span className="version">0.1</span>
        </div>
        <p className="status">
          {error
            ? data && receivedAt
              ? `Not updating. Last data ${clock(receivedAt)}`
              : "Not connected"
            : receivedAt
              ? `Updated ${clock(receivedAt)}`
              : "Connecting"}
          <span className="sep"> · </span>
          <span>Observe only, nothing is changed</span>
        </p>
      </header>

      <main>
        <h1 className="sr-only">GPU fleet overview</h1>

        <div role="status">
          {error && (
            <div className="notice">
              <strong>{ERRORS[error].title}.</strong> {ERRORS[error].help}{" "}
              {data ? "The figures below are old. " : ""}Retrying every 5 seconds.
            </div>
          )}
        </div>

        {!data && !error && <p className="placeholder">Loading fleet data…</p>}

        {data && nodes.length === 0 && (
          <section className="empty">
            <h2>No GPUs reporting yet</h2>
            <p>The server is running but no agent has sent a sample. To try it with simulated GPUs:</p>
            <pre tabIndex={0}>
              <code>go run ./cmd/somniwatt-agent -sim</code>
            </pre>
          </section>
        )}

        {data && nodes.length > 0 && (
          <div className={error ? "stale" : undefined}>
            <Summary overview={data.overview} />
            <Advice items={data.recommendations.items ?? []} />
            <History points={data.history.points ?? []} />
            <Nodes nodes={nodes} />
          </div>
        )}
      </main>
    </div>
  );
}
