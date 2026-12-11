import { Smartphone } from "lucide-react";
import * as React from "react";

import type { Device } from "@/api";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { when, whenDay } from "@/lib/format";

/** DeviceList lists phones connected by Pairing, each with a way to disconnect it. */
export function DeviceList({
  devices,
  onDisconnect,
  empty = "No phones connected.",
}: {
  devices: Device[];
  onDisconnect: (d: Device) => Promise<void>;
  empty?: string;
}) {
  const [busy, setBusy] = React.useState<number | null>(null);
  if (devices.length === 0) return <p className="text-muted-foreground">{empty}</p>;
  return (
    <Card className="overflow-hidden">
      <ul className="divide-y-2 divide-border">
        {devices.map((d) => (
          <li key={d.id} className="flex flex-wrap items-center gap-3 px-4 py-3">
            <span className="flex size-10 shrink-0 items-center justify-center rounded-2xl bg-secondary">
              <Smartphone className="size-5 text-primary" aria-hidden="true" />
            </span>
            <span className="min-w-0 flex-1">
              <span className="block font-semibold break-words">
                {d.name} <span className="font-normal text-muted-foreground">· {d.appName}</span>
              </span>
              <span className="block text-sm text-muted-foreground">
                Connected {whenDay(d.connectedAt)} · last used{" "}
                {when(d.lastSeenAt)}
              </span>
            </span>
            <Button
              type="button"
              variant="outline"
              size="sm"
              disabled={busy !== null}
              onClick={() => {
                setBusy(d.id);
                void onDisconnect(d).finally(() => setBusy(null));
              }}
              aria-label={`Disconnect ${d.name} from ${d.appName}`}
            >
              {busy === d.id ? "Disconnecting…" : "Disconnect"}
            </Button>
          </li>
        ))}
      </ul>
    </Card>
  );
}
