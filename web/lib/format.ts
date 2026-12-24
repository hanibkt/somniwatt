export const money = (n: number, currency: string) =>
  new Intl.NumberFormat("en-US", {
    style: "currency",
    currency,
    maximumFractionDigits: Math.abs(n) >= 1000 ? 0 : 2, // cents would claim a precision we do not have
  }).format(n);

// GPU hours: one decimal below 10, whole numbers above.
export const hours = (h: number) =>
  h > 0 && h < 0.05 ? "< 0.1" : h.toLocaleString("en-US", { maximumFractionDigits: h < 10 ? 1 : 0 });

export const power = (w: number) =>
  w >= 1000 ? `${(w / 1000).toFixed(2)} kW` : `${Math.round(w)} W`;

export const gib = (mib: number) => (mib / 1024).toFixed(mib < 10240 ? 1 : 0);

export function duration(sec: number): string {
  if (sec < 60) return `${Math.floor(sec)} s`;
  const min = Math.floor(sec / 60);
  if (min < 60) return `${min} min`;
  const h = Math.floor(min / 60);
  return min % 60 ? `${h} h ${min % 60} min` : `${h} h`;
}

export const clock = (d: Date | string | number) =>
  new Date(d).toLocaleTimeString("en-GB", { hour: "2-digit", minute: "2-digit", second: "2-digit" });
