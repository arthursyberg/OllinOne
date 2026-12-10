import type { AppNeeds } from "../api.ts";

/** byteSize says how much App Data takes, in the units a person reads: 1.2 GB. */
export function byteSize(bytes: number): string {
  const units = ["B", "kB", "MB", "GB", "TB"];
  let i = 0;
  while (bytes >= 1000 && i < units.length - 1) {
    bytes /= 1000;
    i++;
  }
  return `${i === 0 ? bytes : bytes.toFixed(1)} ${units[i]}`;
}

/** dateTime is a moment from the Hub in the reader's own format. */
export function dateTime(iso: string): string {
  return new Date(iso).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" });
}

/** needsList is what an App Package declares the App needs from the Core, one line each. */
export function needsList(n: AppNeeds): string[] {
  return [
    ...n.databases.map((d) => `${d.engine === "redis" ? "Redis" : "PostgreSQL"} database “${d.name}”`),
    ...n.storage.map((s) => `File storage “${s}”`),
    ...n.secrets.map((s) => `Generated secret “${s}”`),
  ];
}
