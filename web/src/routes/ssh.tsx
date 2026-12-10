import { KeyRound } from "lucide-react";
import * as React from "react";

import { api, type RepairKey } from "@/api";
import { RepairKeyField } from "@/components/repair-key-field";
import { ConfirmButton } from "@/components/dialog";
import { LoadedView } from "@/components/loaded-view";
import { PageHeader, SectionHeading } from "@/components/page-header";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { useAction } from "@/lib/use-action";
import { useLoad } from "@/lib/use-load";
import { useReveal } from "@/lib/use-reveal";

/** SshPage shows the Repair Key, the one SSH key that may log in to the Core, and adds, replaces or removes it. */
export function SshPage() {
  const [key, reload] = useLoad(async () => (await api.repairKey()).key);
  const [done, setDone] = React.useState("");
  const said = useReveal<HTMLDivElement>(done);
  const changed = async (text: string) => {
    await reload();
    setDone(text);
  };
  return (
    <div className="flex flex-col gap-6">
      <PageHeader
        title="SSH"
        lede="For repairs by hand: one SSH key may log in to the Core as root, from your home network only. Never through the Tunnel, and never with a password."
      />
      <div ref={said} className="empty:hidden">
        {done && <Alert>{done}</Alert>}
      </div>
      <LoadedView value={key} retry={reload}>
        {(k) => <SshBody current={k} changed={changed} onStart={() => setDone("")} />}
      </LoadedView>
    </div>
  );
}

function SshBody({
  current,
  changed,
  onStart,
}: {
  current: RepairKey | null;
  changed: (text: string) => Promise<void>;
  onStart: () => void;
}) {
  const save = useAction(async (form: HTMLFormElement) => {
    onStart();
    await api.setRepairKey(String(new FormData(form).get("key")));
    form.reset();
    await changed(current ? "The Repair Key is replaced. The old key can no longer log in." : "The Repair Key is added.");
  });
  return (
    <>
      <section aria-labelledby="repair-key" className="flex flex-col gap-3">
        <SectionHeading id="repair-key" title="Repair Key" />
        <Card className="flex flex-col gap-4 p-4">
          <div className="flex items-start gap-3">
            <span className="flex size-10 shrink-0 items-center justify-center rounded-2xl bg-secondary">
              <KeyRound className="size-5 text-primary" aria-hidden="true" />
            </span>
            {current ? (
              <dl className="grid min-w-0 flex-1 gap-2 text-[15px]">
                {current.comment && <KeyFact name="Name">{current.comment}</KeyFact>}
                <KeyFact name="Type">{current.type}</KeyFact>
                <KeyFact name="Fingerprint">
                  <span className="font-mono text-sm">{current.fingerprint}</span>
                </KeyFact>
              </dl>
            ) : (
              <div>
                <p className="font-semibold">No key</p>
                <p className="text-[15px] text-muted-foreground">Nobody can log in to the Core over SSH.</p>
              </div>
            )}
          </div>
          {current && (
            <div>
              <ConfirmButton
                variant="outline"
                size="sm"
                title="Remove the Repair Key?"
                question="Nobody can log in over SSH until you add another."
                confirmLabel="Remove it"
                pendingLabel="Removing…"
                confirm={async () => {
                  onStart();
                  await api.removeRepairKey();
                  await changed("The Repair Key is removed. Nobody can log in over SSH.");
                }}
              >
                Remove this key
              </ConfirmButton>
            </div>
          )}
        </Card>
      </section>
      <section aria-labelledby="set-key" className="flex flex-col gap-3">
        <SectionHeading id="set-key" title={current ? "Replace it" : "Add a key"} />
        <form
          className="flex flex-col items-start gap-4 [&>div]:w-full"
          onSubmit={(e) => {
            e.preventDefault();
            void save.run(e.currentTarget);
          }}
        >
          <RepairKeyField label={current ? "New SSH public key" : "SSH public key"} />
          {save.error && <Alert variant="destructive">{save.error}</Alert>}
          <Button type="submit" disabled={save.pending}>
            {save.pending ? "Saving…" : current ? "Replace the key" : "Add the key"}
          </Button>
        </form>
      </section>
    </>
  );
}

function KeyFact({ name, children }: { name: string; children: React.ReactNode }) {
  return (
    <div className="min-w-0">
      <dt className="text-sm text-muted-foreground">{name}</dt>
      <dd className="font-semibold [overflow-wrap:anywhere]">{children}</dd>
    </div>
  );
}
