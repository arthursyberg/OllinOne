import { KeyRound } from "lucide-react";
import * as React from "react";

import { api, type RepairKey } from "@/api";
import { RepairKeyField } from "@/components/repair-key-field";
import { ConfirmButton, LoadedView, SectionPage, SubHeading } from "@/components/section-page";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { useAction } from "@/lib/use-action";
import { useLoad } from "@/lib/use-load";

/** SshPage shows the Repair Key, the one SSH key that may log in to the Core, and adds, replaces or removes it. */
export function SshPage() {
  const [key, reload] = useLoad(async () => (await api.repairKey()).key);
  const [done, setDone] = React.useState("");
  const changed = async (text: string) => {
    await reload();
    setDone(text);
  };
  return (
    <SectionPage
      title="SSH"
      lede="For repairs by hand: one SSH key may log in to the Core as root, from your home network only. Never through the Tunnel, and never with a password."
    >
      {done && <Alert>{done}</Alert>}
      <LoadedView value={key}>{(k) => <SshBody current={k} changed={changed} onStart={() => setDone("")} />}</LoadedView>
    </SectionPage>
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
  const remove = useAction(async () => {
    onStart();
    await api.removeRepairKey();
    await changed("The Repair Key is removed. Nobody can log in over SSH.");
  });
  return (
    <>
      <section aria-labelledby="repair-key" className="flex flex-col gap-3">
        <SubHeading id="repair-key">Repair Key</SubHeading>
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
                label="Remove this key"
                question="Remove the Repair Key? Nobody can log in over SSH until you add another."
                confirmLabel="Remove it"
                pending={remove.pending}
                onConfirm={remove.run}
              />
            </div>
          )}
          {remove.error && <Alert variant="destructive">{remove.error}</Alert>}
        </Card>
      </section>
      <section aria-labelledby="set-key" className="flex flex-col gap-3">
        <SubHeading id="set-key">{current ? "Replace it" : "Add a key"}</SubHeading>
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
