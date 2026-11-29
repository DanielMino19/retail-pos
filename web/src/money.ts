/** Formats minor units (cents) as a decimal string: 595 -> "5.95". */
export function money(cents: number): string {
  const sign = cents < 0 ? "-" : "";
  const abs = Math.abs(cents);
  return `${sign}${Math.floor(abs / 100)}.${String(abs % 100).padStart(2, "0")}`;
}

/** Same rounding rule as the backend: half-up, per line. */
export function lineTax(net: number, taxBps: number): number {
  return Math.floor((net * taxBps + 5000) / 10000);
}
