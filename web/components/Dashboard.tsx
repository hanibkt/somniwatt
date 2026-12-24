"use client";

import { useCallback, useEffect, useState } from "react";
import type { Dashboard as Data, DashboardError, Extras } from "@/lib/types";
import { clock } from "@/lib/format";
import Summary from "./Summary";
import Advice from "./Advice";
import History from "./History";
import Nodes from "./Nodes";
import Savings from "./Savings";
import Teams from "./Teams";

const REFRESH_MS = 5000;
const EXTRAS_MS = 60_000;

const ERRORS: Record<DashboardError, { title: string; help: string }> = {
  unreachable: {
    title: "Server unreachable",
    help: "Check that somniwatt-server is running.",
  },
  unauthorized: {
    title: "Sign-in required",
    help: "Reload the page and enter the server token as the password. Any user name works.",
  },
  bad_response: {
    title: "Unexpected answer from the server",
    help: "Check the somniwatt-server log, then reload the page.",
  },
};

async function get<T>(path: string): Promise<T> {
  const res = await fetch(path, { cache: "no-store", signal: AbortSignal.timeout(8000) });
  if (!res.ok) throw res.status === 401 ? "unauthorized" : "bad_response";
  return res.json().catch(() => {
    throw "bad_response";
  });
}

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
        const [overview, history, recommendations] = await Promise.all([
          get<Data["overview"]>("/v1/overview"),
          get<Data["history"]>("/v1/history?minutes=60"),
          get<Data["recommendations"]>("/v1/recommendations"),
        ]);
        if (!overview?.totals) throw "bad_response";
        if (stopped) return;
        setData({ overview, history, recommendations });
        setReceivedAt(Date.now());
        setError(null);
      } catch (e) {
        // Anything that is not one of our codes is a network failure or a timeout.
        if (!stopped) setError(typeof e === "string" ? (e as DashboardError) : "unreachable");
      }
      if (!stopped) timer = setTimeout(load, REFRESH_MS);
    }

    load();
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  }, []);

  const [extras, setExtras] = useState<Extras>({ savings: null, teams: null, actions: null });

  // Secondary answers: a failure keeps what is already shown and never affects the rest of the page.
  const loadExtra = useCallback(async <K extends keyof Extras>(key: K, path: string) => {
    try {
      const value = await get<Extras[K]>(path);
      if (value) setExtras((old) => ({ ...old, [key]: value }));
    } catch {}
  }, []);
  const loadActions = useCallback(() => loadExtra("actions", "/v1/actions"), [loadExtra]);

  useEffect(() => {
    const load = () => {
      loadExtra("savings", "/v1/savings?days=14");
      loadExtra("teams", "/v1/teams");
      loadActions();
    };
    load();
    const timer = setInterval(load, EXTRAS_MS);
    return () => clearInterval(timer);
  }, [loadExtra, loadActions]);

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
          <span>{data?.overview.actionsAllowed ? "Acts only when you approve" : "Observe only, nothing is changed"}</span>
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
            <Savings savings={extras.savings} currency={data.overview.currency} />
            <Advice
              items={data.recommendations.items ?? []}
              currency={data.overview.currency}
              actionsAllowed={data.overview.actionsAllowed}
            />
            <Teams slurm={data.overview.slurm} items={extras.teams?.items ?? []} currency={data.overview.currency} />
            <History points={data.history.points ?? []} />
            <Nodes
              nodes={nodes}
              actionsAllowed={data.overview.actionsAllowed}
              wakeSec={extras.savings?.wakeSec || 300}
              actions={extras.actions?.items ?? []}
              onSent={loadActions}
            />
          </div>
        )}
      </main>
    </div>
  );
}
