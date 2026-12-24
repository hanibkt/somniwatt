// Mirrors internal/api/api.go, the wire contract.

export type GPUState = "busy" | "cooling" | "idle";
export type NodeState = "active" | "idle" | "offline";

export interface GPUStatus {
  index: number;
  uuid: string;
  name: string;
  utilPct: number;
  memUsedMiB: number;
  memTotalMiB: number;
  tempC: number;
  powerW: number;
  powerLimitW: number;
  state: GPUState;
  idleSinceSec: number;
}

export interface Node {
  name: string;
  state: NodeState;
  gpus: GPUStatus[] | null;
}

export interface Totals {
  gpus: number;
  busy: number;
  idle: number;
  powerW: number;
  idleCostPerHour: number;
  wastedCost: number;
  idleKWh: number;
  observedSec: number;
}

export interface Overview {
  updatedAt: string;
  currency: string;
  gpuHourlyPrice: number;
  totals: Totals;
  nodes: Node[] | null;
}

export interface Point {
  time: string;
  avgUtilPct: number;
  powerW: number;
  idleGPUs: number;
}

export type RecType = "power_cap" | "node_sleep" | "place_here" | "keep_awake";

export interface Recommendation {
  id: string;
  type: RecType;
  node?: string;
  gpuIndex?: number;
  title: string;
  reason: string;
  estSavingPerHour: number;
  estSavingW: number;
}

// The three /v1 answers the page shows. Go encodes empty slices as null, hence the nulls.
export interface Dashboard {
  overview: Overview;
  history: { points: Point[] | null };
  recommendations: { items: Recommendation[] | null };
}

export type DashboardError = "unreachable" | "unauthorized" | "bad_response";
