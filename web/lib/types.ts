// Mirrors internal/api/api.go, the wire contract.

export type GPUState = "busy" | "cooling" | "idle";
export type NodeState = "active" | "idle" | "offline";
export type NodeLevel = "active" | "warm" | "light" | "deep";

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
  jobID?: string;
  team?: string;
}

export interface Node {
  name: string;
  state: NodeState;
  level: NodeLevel | ""; // empty when offline
  gpus: GPUStatus[] | null;
}

export interface Carbon {
  gPerKWh: number;
  country?: string;
  source: string;
  idleKg: number;
}

export interface Flex {
  nowW: number;
  typicalW: number;
  hours: number;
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
  carbon?: Carbon;
  flex?: Flex;
  slurm: "off" | "ok" | "error";
  actionsAllowed: boolean;
  nodes: Node[] | null;
}

export interface Point {
  time: string;
  avgUtilPct: number;
  powerW: number;
  idleGPUs: number;
}

export type RecType = "power_cap" | "node_sleep" | "place_here" | "keep_awake" | "free_job" | "only_node" | "unload";

export interface Recommendation {
  id: string;
  type: RecType;
  node?: string;
  gpuIndex?: number;
  jobID?: string;
  team?: string;
  title: string;
  reason: string;
  do: string;
  caution?: string;
  command?: string; // to copy; never run by SomniWatt
  estSavingPerHour: number;
  estSavingW: number;
}

export interface Scenario {
  name: "cautious" | "balanced" | "maximum";
  sleepAfterMin: number;
  warmNodes: number;
  freedGPUHours: number;
  value: number;
  kWh: number;
  co2Kg: number;
  sleeps: number;
  covered: number;
  delayed: number;
  longestWaitSec: number;
}

export interface Savings {
  days: number;
  observedSec: number;
  wakeSec: number;
  returns: number;
  scenarios: Scenario[] | null;
}

export interface TeamUsage {
  team: string;
  gpuHours: number;
  idleGPUHours: number;
  idleCost: number;
}

export type ActionKind = "sleep" | "wake";

export interface ActionRequest {
  node: string;
  kind: ActionKind;
}

export interface Action {
  time: string;
  node: string;
  kind: ActionKind;
  state: "sent" | "failed";
  error?: string;
}

// Answers that are fetched less often; each stays null until it has arrived once.
export interface Extras {
  savings: Savings | null;
  teams: { items: TeamUsage[] | null } | null;
  actions: { items: Action[] | null } | null;
}

// The three /v1 answers the page shows. Go encodes empty slices as null, hence the nulls.
export interface Dashboard {
  overview: Overview;
  history: { points: Point[] | null };
  recommendations: { items: Recommendation[] | null };
}

export type DashboardError = "unreachable" | "unauthorized" | "bad_response";
