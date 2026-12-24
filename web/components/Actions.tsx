"use client";

import { useEffect, useRef, useState } from "react";
import type { Action, ActionKind, ActionRequest } from "@/lib/types";

export const ACTION: Record<ActionKind, string> = { sleep: "Put to sleep", wake: "Wake" };

// Sends one approved action. Returns the sentence to show; nothing is assumed to have changed.
async function send(request: ActionRequest): Promise<string> {
  try {
    const res = await fetch("/v1/actions", {
      method: "POST",
      credentials: "same-origin",
      headers: { "Content-Type": "application/json", "X-SomniWatt-Action": "1" },
      body: JSON.stringify(request),
      signal: AbortSignal.timeout(30_000),
    });
    const text = (await res.text()).trim();
    let body: { error?: string; state?: string } | null = null;
    try {
      body = JSON.parse(text);
    } catch {}
    if (res.ok && body?.state !== "failed") return "Sent to Slurm. The node may take a few minutes.";
    return body?.error || text || `The server refused the request (${res.status}).`;
  } catch {
    return "No answer from the server. Check the recent actions before trying again.";
  }
}

interface Props {
  request: ActionRequest;
  wakeSec: number;
  onSent: () => void;
  onClose: () => void;
}

export function ConfirmAction({ request, wakeSec, onSent, onClose }: Props) {
  const dialog = useRef<HTMLDialogElement>(null);
  const [sending, setSending] = useState(false);
  const [result, setResult] = useState<string | null>(null);
  const { node, kind } = request;
  const minutes = Math.max(1, Math.round(wakeSec / 60));
  const wait = `about ${minutes} ${minutes === 1 ? "minute" : "minutes"}`;

  useEffect(() => {
    if (!dialog.current?.open) dialog.current?.showModal();
  }, []);

  async function confirm() {
    setSending(true);
    setResult(await send(request));
    onSent();
  }

  return (
    <dialog ref={dialog} onClose={onClose} aria-labelledby="confirm-h" aria-describedby="confirm-p">
      <h3 id="confirm-h">
        {ACTION[kind]}: {node}
      </h3>
      <p id="confirm-p">
        {kind === "sleep"
          ? `Slurm will switch ${node} off. No running job is stopped. Waking takes ${wait}.`
          : `Slurm will switch ${node} on. It can take jobs after ${wait}.`}
      </p>
      <p role="status">{result ?? (sending ? "Sending…" : "")}</p>
      <div className="buttons">
        <button type="button" autoFocus onClick={() => dialog.current?.close()}>
          {result === null ? "Cancel" : "Close"}
        </button>
        {result === null && (
          <button type="button" className="primary" disabled={sending} onClick={confirm}>
            {ACTION[kind]}
          </button>
        )}
      </div>
    </dialog>
  );
}

export function RecentActions({ items }: { items: Action[] }) {
  if (items.length === 0) return null;
  return (
    <div className="recent">
      <h3>Recent actions</h3>
      <ul className="log">
        {items.slice(0, 5).map((a) => (
          <li key={`${a.time} ${a.node} ${a.kind}`}>
            {new Date(a.time).toLocaleString("en-GB", { day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" })}
            {" · "}
            {ACTION[a.kind] ?? a.kind} {a.node}
            {" · "}
            {a.state === "failed" ? `Failed${a.error ? `: ${a.error}` : ""}` : "Sent to Slurm"}
          </li>
        ))}
      </ul>
    </div>
  );
}
