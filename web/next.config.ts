import type { NextConfig } from "next";
import { PHASE_DEVELOPMENT_SERVER } from "next/constants";

export default function config(phase: string): NextConfig {
  const base: NextConfig = { poweredByHeader: false, turbopack: { root: __dirname } };

  // Production is a static export served by somniwatt-server on the same origin.
  // Only `next dev` needs a proxy, and rewrites do not work with an export.
  if (phase === PHASE_DEVELOPMENT_SERVER) {
    return {
      ...base,
      rewrites: async () => [{ source: "/v1/:path*", destination: "http://127.0.0.1:8090/v1/:path*" }],
    };
  }
  return { ...base, output: "export" };
}
