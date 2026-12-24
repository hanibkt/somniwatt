import type { Dashboard, DashboardError } from "@/lib/types";

// The only place that talks to somniwatt-server, so the token stays on this side.
export const dynamic = "force-dynamic";

class UpstreamError extends Error {
  constructor(readonly kind: DashboardError) {
    super(kind);
  }
}

async function get<T>(path: string): Promise<T> {
  const base = (process.env.SOMNIWATT_API_URL || "http://127.0.0.1:8090").replace(/\/+$/, "");
  const token = process.env.SOMNIWATT_TOKEN;

  let res: Response;
  try {
    res = await fetch(base + path, {
      cache: "no-store",
      headers: token ? { Authorization: `Bearer ${token}` } : undefined,
      signal: AbortSignal.timeout(4000),
    });
  } catch {
    throw new UpstreamError("unreachable");
  }
  if (res.status === 401 || res.status === 403) throw new UpstreamError("unauthorized");
  if (!res.ok) throw new UpstreamError("bad_response");
  try {
    return (await res.json()) as T;
  } catch {
    throw new UpstreamError("bad_response");
  }
}

export async function GET() {
  const headers = { "Cache-Control": "no-store" };
  try {
    const [overview, history, recommendations] = await Promise.all([
      get<Dashboard["overview"]>("/v1/overview"),
      get<Dashboard["history"]>("/v1/history?minutes=60"),
      get<Dashboard["recommendations"]>("/v1/recommendations"),
    ]);
    if (!overview?.totals) throw new UpstreamError("bad_response");
    return Response.json({ overview, history, recommendations }, { headers });
  } catch (e) {
    const error = e instanceof UpstreamError ? e.kind : "bad_response";
    return Response.json({ error }, { status: 502, headers });
  }
}
