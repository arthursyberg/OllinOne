import { Download, Printer } from "lucide-react";

import type { RecoveryKit } from "@/api";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { download, recoveryKitText } from "@/lib/recovery-kit";

/** The keys of a Recovery Kit, with what each is for. */
const keys: { key: keyof RecoveryKit; label: string; use: string }[] = [
  {
    key: "recoveryCode",
    label: "Emergency Admin recovery code",
    use: "Signs you in when you lose your authenticator app, and opens Tunnel Repair if the Tunnel breaks. It works once for signing in: the Hub then shows a new one.",
  },
  {
    key: "backupKey",
    label: "Backup encryption key",
    use: "Opens your backups, and brings your Hub back on a new machine. Without it nobody can read them, not even you.",
  },
  {
    key: "diskRecoveryKey",
    label: "Disk recovery key",
    use: "Unlocks this machine's data disk if the machine cannot do it by itself.",
  },
];

/**
 * RecoveryKitSheet shows the keys of a Recovery Kit with buttons to print
 * and download them. Printing gives one page of its own: the rest of the
 * screen must be print:hidden. update says the kit holds only the keys that
 * change, to keep with an earlier one.
 */
export function RecoveryKitSheet({ kit, update = false }: { kit: RecoveryKit; update?: boolean }) {
  const shown = keys.flatMap((k) => (kit[k.key] ? [{ ...k, value: kit[k.key]! }] : []));
  return (
    <>
      <div className="flex flex-col gap-3 print:hidden">
        {shown.map((k) => (
          <Card key={k.key} className="flex flex-col gap-1.5 border-dashed p-4">
            <p className="text-[15px] font-semibold">{k.label}</p>
            <p className="font-mono text-lg leading-snug tracking-wide [overflow-wrap:anywhere]">{k.value}</p>
            <p className="text-sm leading-snug text-muted-foreground">{k.use}</p>
          </Card>
        ))}
        <div className="flex flex-wrap gap-2">
          <Button type="button" variant="secondary" onClick={() => window.print()}>
            <Printer aria-hidden="true" />
            Print
          </Button>
          <Button
            type="button"
            variant="secondary"
            onClick={() =>
              download("ollinone-recovery-kit.txt", recoveryKitText(kit.recoveryCode ?? "", kit.diskRecoveryKey, kit.backupKey))
            }
          >
            <Download aria-hidden="true" />
            Download
          </Button>
        </div>
      </div>

      <section className="hidden break-inside-avoid print:block">
        <p className="font-display text-lg font-black">OllinOne</p>
        <h1 className="font-display text-3xl font-black">{update ? "Recovery Kit: new key" : "Recovery Kit"}</h1>
        <p className="mt-2 text-sm">
          For the Hub at <strong>{location.host}</strong>, printed {new Date().toLocaleDateString(undefined, { dateStyle: "long" })}.
        </p>
        <p className="mt-2 text-sm">
          Keep this page outside the Hub, somewhere safe. Anyone holding it can take over your Hub.
          {update && " It replaces only the key below: keep the rest of your earlier Recovery Kit with it."}
        </p>
        {shown.map((k) => (
          <div key={k.key} className="mt-5 break-inside-avoid rounded-xl border-2 p-4">
            <h2 className="font-display text-lg font-extrabold">{k.label}</h2>
            <p className="my-2 font-mono text-xl tracking-wide [overflow-wrap:anywhere]">{k.value}</p>
            <p className="text-sm">{k.use}</p>
          </div>
        ))}
      </section>
    </>
  );
}
