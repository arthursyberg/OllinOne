import { ShieldCheck } from "lucide-react";
import { Link, Navigate, useNavigate } from "react-router";

import { api } from "@/api";
import { FlowScreen, Loading } from "@/components/flow-screen";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { download, recoveryKitText } from "@/lib/recovery-kit";
import { useAction } from "@/lib/use-action";
import { useLoad } from "@/lib/use-load";
import { useUser } from "@/session";

/**
 * RecoveryKitPage is /recovery-kit: it asks an Admin to add the backup key
 * to their Recovery Kit, which a Hub set up before backups existed did not
 * include, and to type it back once saved.
 */
export function RecoveryKitPage() {
  const user = useUser();
  if (user.role !== "admin" || !user.secondFactor) return <Navigate to="/" replace />;
  return <RecoveryKitPrompt />;
}

function RecoveryKitPrompt() {
  const navigate = useNavigate();
  const [kit] = useLoad(() => api.recoveryKit());
  const action = useAction(async (typed: string) => {
    await api.recoveryKitSaved(typed);
    navigate("/", { replace: true });
  });

  if (kit.state === "loading") return <Loading />;
  if (kit.state === "failed")
    return (
      <FlowScreen icon={ShieldCheck} title="Your Recovery Kit">
        <Alert variant="destructive">{kit.message}</Alert>
        <BackHome />
      </FlowScreen>
    );
  const backupKey = kit.data.backupKey;
  if (kit.data.backupKeySaved || !backupKey)
    return (
      <FlowScreen icon={ShieldCheck} title="Your Recovery Kit is up to date" lede="It holds everything needed to restore your backups.">
        <BackHome />
      </FlowScreen>
    );

  return (
    <FlowScreen
      icon={ShieldCheck}
      kicker="Keep this safe"
      title="Update your Recovery Kit"
      lede="Your Hub backs everything up every night, encrypted with the key below. Without it, nobody can open the backups, not even you, if this machine dies. Add it to your Recovery Kit and keep it outside the Hub."
    >
      <Card className="flex flex-col gap-2 border-dashed p-5">
        <p className="text-[15px] font-semibold">Backup encryption key</p>
        <p className="font-mono text-lg tracking-wide break-all">{backupKey}</p>
      </Card>
      <div className="mt-3 flex gap-2 print:hidden">
        <Button type="button" variant="secondary" onClick={() => window.print()}>
          Print
        </Button>
        <Button
          type="button"
          variant="secondary"
          onClick={() => download("ollinone-recovery-kit.txt", recoveryKitText("", undefined, backupKey))}
        >
          Download the updated Kit
        </Button>
      </div>
      <form
        className="mt-6 flex flex-1 flex-col print:hidden"
        onSubmit={(e) => {
          e.preventDefault();
          void action.run(String(new FormData(e.currentTarget).get("backupKey")));
        }}
      >
        <div className="flex flex-col gap-3">
          <Label htmlFor="backupKey">Type the backup encryption key back to confirm you saved it</Label>
          <Input id="backupKey" name="backupKey" autoComplete="off" spellCheck={false} required className="font-mono" />
        </div>
        <div className="mt-auto flex flex-col gap-2 pt-6">
          {action.error && <Alert variant="destructive">{action.error}</Alert>}
          <Button type="submit" size="lg" disabled={action.pending} className="w-full">
            {action.pending ? "Checking…" : "I saved it"}
          </Button>
          <Button asChild variant="ghost" size="lg" className="w-full">
            <Link to="/">Later</Link>
          </Button>
        </div>
      </form>
    </FlowScreen>
  );
}

function BackHome() {
  return (
    <Button asChild size="lg" className="mt-auto w-full">
      <Link to="/">Go home</Link>
    </Button>
  );
}
