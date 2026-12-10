import { ChevronRight, type LucideIcon, ShieldAlert } from "lucide-react";
import { Link } from "react-router";

/** NoticeCard leads somewhere an Admin should go, saying why. */
export function NoticeCard({ to, icon: Icon, title, detail }: { to: string; icon: LucideIcon; title: string; detail: string }) {
  return (
    <Link to={to} className="flex items-center gap-3.5 rounded-3xl bg-secondary p-4 hover:bg-secondary/80">
      <span className="flex size-11 shrink-0 items-center justify-center rounded-2xl bg-card">
        <Icon className="size-[22px] text-primary" aria-hidden="true" />
      </span>
      <span className="min-w-0 flex-1">
        <span className="block font-bold">{title}</span>
        <span className="line-clamp-2 block text-sm text-muted-foreground">{detail}</span>
      </span>
      <ChevronRight className="size-5 shrink-0 text-muted-foreground" aria-hidden="true" />
    </Link>
  );
}

/** RecoveryKitNotice asks an Admin whose Recovery Kit has no backup key to add it. */
export function RecoveryKitNotice() {
  return (
    <NoticeCard
      to="/recovery-kit"
      icon={ShieldAlert}
      title="Update your Recovery Kit"
      detail="Add your backup key to it: without it, nobody can open your backups"
    />
  );
}
