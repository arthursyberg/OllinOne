import { ChevronRight, Cloud, HardDrive, type LucideIcon, Network, Plus, ShieldAlert, Usb } from "lucide-react";
import * as React from "react";
import { Link } from "react-router";

import { api, type Backup, type Backups, type Destination, type DestinationKind } from "@/api";
import {
  ConfirmButton,
  LoadedView,
  SectionPage,
  Select,
  StatusDot,
  SubHeading,
  type Tone,
  toneOf,
  when,
} from "@/components/section-page";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { backupGlance, testRestoreGlance, testRestoreSummary } from "@/lib/backup-status";
import { useAction } from "@/lib/use-action";
import { useLoad } from "@/lib/use-load";

interface BackupsData {
  backups: Backups;
  destinations: Destination[];
  filesystems: string[];
  /** App names by id, Uninstalled Apps whose data is kept included. */
  names: Map<string, string>;
  kitOutdated: boolean;
}

async function loadBackups(): Promise<BackupsData> {
  const [backups, { apps }, { keptData }, dests, kit] = await Promise.all([
    api.backups(),
    api.allApps(),
    api.keptData(),
    api.destinations(),
    // The Recovery Kit prompt is a nudge: the screen works without it.
    api.recoveryKit().catch(() => null),
  ]);
  const names = new Map<string, string>();
  for (const a of apps) names.set(a.id, a.name);
  for (const k of keptData) names.set(k.appId, `${k.name} (Uninstalled)`);
  return {
    backups,
    destinations: dests.destinations,
    filesystems: dests.filesystems,
    names,
    kitOutdated: !!kit && !kit.backupKeySaved && !!kit.backupKey,
  };
}

/** Feedback is what the last action on the screen did. */
type Feedback = { text: string; ok: boolean } | null;

/** Done records an action that changed backups: it reloads the screen, then says what happened. */
type Done = (text: string, ok?: boolean) => Promise<void>;

/**
 * BackupsPage shows where backups go, with how the last backup to each
 * Backup Destination and the last Test Restore from it went, and the
 * backups on the Hub's disk, each of which can restore an App.
 */
export function BackupsPage() {
  const [data, reload] = useLoad(loadBackups);
  const [feedback, setFeedback] = React.useState<Feedback>(null);
  const done: Done = async (text: string, ok = true) => {
    await reload();
    setFeedback({ text, ok });
  };
  return (
    <SectionPage
      title="Backups"
      lede="Every night the Hub backs up all Apps' data and its own state, encrypted, to its own disk and to every place below."
    >
      <LoadedView value={data}>{(d) => <BackupsBody data={d} feedback={feedback} done={done} />}</LoadedView>
    </SectionPage>
  );
}

function BackupsBody({
  data,
  feedback,
  done,
}: {
  data: BackupsData;
  feedback: Feedback;
  done: Done;
}) {
  const describe = (name: string) => data.destinations.find((d) => d.name === name)?.description ?? name;
  const backUp = useAction(async () => {
    await api.takeBackup();
    await done("Backup taken.");
  });
  const test = useAction(async () => {
    const { results } = await api.testRestore();
    const summary = testRestoreSummary(results, describe);
    await done(summary.text + (summary.ok ? "" : " See below."), summary.ok);
  });
  const sampleName = (app: string) => (app === "hub" ? "the Hub's own state" : (data.names.get(app) ?? app));
  const external = data.destinations.find((d) => d.name === "external");
  const bucket = data.destinations.find((d) => d.name === "bucket");
  const hubDiskBackup = backupGlance(data.backups);

  return (
    <>
      {data.kitOutdated && (
        <Link
          to="/recovery-kit"
          className="flex items-center gap-3.5 rounded-3xl bg-secondary p-4 outline-none hover:bg-secondary/80 focus-visible:ring-4 focus-visible:ring-ring/40"
        >
          <span className="flex size-11 shrink-0 items-center justify-center rounded-2xl bg-card">
            <ShieldAlert className="size-[22px] text-primary" aria-hidden="true" />
          </span>
          <span className="min-w-0 flex-1">
            <span className="block font-bold">Update your Recovery Kit</span>
            <span className="block text-sm text-muted-foreground">
              Add your backup key to it: without it, nobody can open your backups
            </span>
          </span>
          <ChevronRight className="size-5 shrink-0 text-muted-foreground" aria-hidden="true" />
        </Link>
      )}

      {feedback && <Alert variant={feedback.ok ? "default" : "destructive"}>{feedback.text}</Alert>}
      {hubDiskBackup.state === "failed" && (
        <Alert variant="destructive">The last backup failed: {hubDiskBackup.error}</Alert>
      )}

      <div className="flex flex-col gap-2">
        <div className="flex flex-wrap gap-2">
          <Button type="button" disabled={backUp.pending || test.pending} onClick={() => void backUp.run()}>
            {backUp.pending ? "Backing up…" : "Back up now"}
          </Button>
          <Button
            type="button"
            variant="secondary"
            disabled={backUp.pending || test.pending}
            onClick={() => void test.run()}
          >
            {test.pending ? "Test-restoring…" : "Test restore now"}
          </Button>
        </div>
        {(backUp.error || test.error) && <Alert variant="destructive">{backUp.error || test.error}</Alert>}
      </div>

      <section aria-labelledby="destinations" className="flex flex-col gap-3">
        <SubHeading id="destinations">Where backups go</SubHeading>
        <p className="max-w-prose text-[15px] leading-relaxed text-muted-foreground">
          Keep copies off this machine too: on a drive or a share on your network, and in a bucket you own with an
          S3-compatible provider such as Backblaze B2. Every week the Hub restores a sampled App from each place, to
          prove its backups can be read back.
        </p>
        <ul className="flex flex-col gap-3">
          {data.destinations.map((d) => (
            <DestinationItem key={d.name} d={d} filesystems={data.filesystems} sampleName={sampleName} done={done} />
          ))}
          {!external && (
            <AddDestination label="Add a drive or share" icon={Usb}>
              {(close) => <ExternalForm filesystems={data.filesystems} onCancel={close} done={done} />}
            </AddDestination>
          )}
          {!bucket && (
            <AddDestination label="Add a bucket" icon={Cloud}>
              {(close) => <BucketForm onCancel={close} done={done} />}
            </AddDestination>
          )}
        </ul>
      </section>

      <section aria-labelledby="on-disk" className="flex flex-col gap-3">
        <SubHeading id="on-disk">Backups on the Hub's disk</SubHeading>
        <p className="text-[15px] text-muted-foreground">
          Kept: the last backup of each of 7 days, 4 weeks and 12 months.
        </p>
        {data.backups.backups.length === 0 ? (
          <p className="text-muted-foreground">No backups yet.</p>
        ) : (
          <Card className="overflow-hidden">
            <ul className="divide-y-2 divide-border">
              {data.backups.backups.map((b) => (
                <BackupItem key={b.id} backup={b} names={data.names} done={done} />
              ))}
            </ul>
          </Card>
        )}
      </section>
    </>
  );
}

const kindIcons: Record<DestinationKind, LucideIcon> = {
  "hub-disk": HardDrive,
  folder: HardDrive,
  drive: Usb,
  nfs: Network,
  smb: Network,
  s3: Cloud,
};

function capitalize(s: string): string {
  return s.charAt(0).toUpperCase() + s.slice(1);
}

/**
 * DestinationItem is one Backup Destination with its last backup and last
 * Test Restore at a glance, and, for those an Admin added, changing or
 * removing it.
 */
function DestinationItem({
  d,
  filesystems,
  sampleName,
  done,
}: {
  d: Destination;
  filesystems: string[];
  sampleName: (app: string) => string;
  done: Done;
}) {
  const [editing, setEditing] = React.useState(false);
  const saved: Done = async (text) => {
    setEditing(false);
    await done(text);
  };
  const remove = useAction(async () => {
    await api.removeDestination(d.name);
    await done(`Backups no longer go to ${d.description}.`);
  });
  const Icon = kindIcons[d.kind] ?? HardDrive;
  const backup = backupGlance(d);
  const test = testRestoreGlance(d);
  return (
    <li>
      <Card className="flex flex-col gap-3 p-4">
        <div className="flex items-center gap-3">
          <span className="flex size-10 shrink-0 items-center justify-center rounded-2xl bg-secondary">
            <Icon className="size-5 text-primary" aria-hidden="true" />
          </span>
          <p className="min-w-0 flex-1 font-semibold break-words">{capitalize(d.description)}</p>
        </div>
        <dl className="grid gap-2 sm:grid-cols-2">
          <Glance label="Last backup" tone={toneOf(backup.state)}>
            {backup.state === "never" && "None yet"}
            {backup.state === "ok" && when(backup.at)}
            {backup.state === "failed" && (
              <>
                Failed {when(backup.at)}: {backup.error}
                <span className="block text-muted-foreground">
                  {backup.lastSuccessAt ? `Last good: ${when(backup.lastSuccessAt)}` : "No good backup here yet"}
                </span>
              </>
            )}
          </Glance>
          <Glance label="Last test restore" tone={toneOf(test.state)}>
            {test.state === "never" && "Not tested yet"}
            {test.state === "ok" && (
              <>
                {when(test.at)}
                <span className="block text-muted-foreground">{capitalize(sampleName(test.app))} came back intact</span>
              </>
            )}
            {test.state === "failed" && (
              <>
                Failed {when(test.at)}: {test.error}
              </>
            )}
          </Glance>
        </dl>
        {d.name !== "hub-disk" &&
          (editing ? (
            <div className="border-t-2 border-border pt-4">
              {d.name === "external" ? (
                <ExternalForm filesystems={filesystems} current={d} onCancel={() => setEditing(false)} done={saved} />
              ) : (
                <BucketForm current={d} onCancel={() => setEditing(false)} done={saved} />
              )}
            </div>
          ) : (
            <div className="flex flex-wrap gap-2">
              <Button type="button" variant="outline" size="sm" onClick={() => setEditing(true)}>
                Edit
              </Button>
              <ConfirmButton
                label="Stop backing up here"
                question={`Stop backing up to ${d.description}? The backups already there stay.`}
                confirmLabel="Stop backing up here"
                pending={remove.pending}
                onConfirm={remove.run}
              />
            </div>
          ))}
        {remove.error && <Alert variant="destructive">{remove.error}</Alert>}
      </Card>
    </li>
  );
}

function Glance({
  label,
  tone,
  children,
}: {
  label: string;
  tone: Tone;
  children: React.ReactNode;
}) {
  return (
    <div className="flex gap-2.5 rounded-2xl bg-secondary/60 px-3.5 py-2.5">
      <StatusDot tone={tone} />
      <div className="min-w-0 text-[15px] leading-snug">
        <dt className="text-sm font-semibold text-muted-foreground">{label}</dt>
        <dd className={tone === "failed" ? "break-words text-destructive" : "break-words"}>{children}</dd>
      </div>
    </div>
  );
}

/** AddDestination is a button that opens the form adding a Backup Destination. */
function AddDestination({
  label,
  icon: Icon,
  children,
}: {
  label: string;
  icon: LucideIcon;
  children: (close: () => void) => React.ReactNode;
}) {
  const [open, setOpen] = React.useState(false);
  return (
    <li>
      {open ? (
        <Card className="flex flex-col gap-3 p-4">
          <p className="flex items-center gap-2 font-display text-lg font-extrabold">
            <Icon className="size-5 text-primary" aria-hidden="true" />
            {label}
          </p>
          {children(() => setOpen(false))}
        </Card>
      ) : (
        <button
          type="button"
          onClick={() => setOpen(true)}
          className="flex min-h-14 w-full cursor-pointer items-center gap-3 rounded-2xl border-2 border-dashed border-border px-4 py-3 text-left font-semibold outline-none hover:bg-secondary focus-visible:ring-4 focus-visible:ring-ring/40"
        >
          <Plus className="size-5 text-primary" aria-hidden="true" />
          {label}
        </button>
      )}
    </li>
  );
}

/** Field is a labelled text box, with a hint below it. */
function Field({
  label,
  name,
  defaultValue = "",
  type = "text",
  optional = false,
  hint,
}: {
  label: string;
  name: string;
  defaultValue?: string;
  type?: string;
  optional?: boolean;
  hint?: string;
}) {
  const id = React.useId();
  return (
    <div className="flex flex-col gap-2">
      <Label htmlFor={id}>
        {label}
        {optional && <span className="font-normal text-muted-foreground"> (optional)</span>}
      </Label>
      <Input
        id={id}
        name={name}
        type={type}
        defaultValue={defaultValue}
        required={!optional}
        autoComplete={type === "password" ? "new-password" : "off"}
        spellCheck={false}
        aria-describedby={hint ? `${id}-hint` : undefined}
        className="h-11 px-4 text-base"
      />
      {hint && (
        <p id={`${id}-hint`} className="text-sm text-muted-foreground">
          {hint}
        </p>
      )}
    </div>
  );
}

/**
 * DestinationForm sends a Backup Destination's settings to the Hub, which
 * reaches it and checks it before saving anything.
 */
function DestinationForm({
  name,
  children,
  onCancel,
  onSaved,
}: {
  name: "external" | "bucket";
  children: React.ReactNode;
  onCancel: () => void;
  onSaved: () => Promise<void>;
}) {
  const save = useAction(async (settings: Record<string, string>) => {
    await api.setDestination(name, settings);
    await onSaved();
  });
  return (
    <form
      className="flex flex-col gap-4"
      onSubmit={(e) => {
        e.preventDefault();
        const settings: Record<string, string> = {};
        for (const [k, v] of new FormData(e.currentTarget).entries()) if (typeof v === "string") settings[k] = v;
        void save.run(settings);
      }}
    >
      {children}
      {save.error && <Alert variant="destructive">{save.error}</Alert>}
      <div className="flex flex-wrap items-center gap-2">
        <Button type="submit" disabled={save.pending}>
          {save.pending ? "Testing…" : "Test and save"}
        </Button>
        <Button type="button" variant="ghost" disabled={save.pending} onClick={onCancel}>
          Cancel
        </Button>
      </div>
      {save.pending && (
        <p className="text-sm text-muted-foreground" role="status">
          The Hub is reaching it and checking it can write there.
        </p>
      )}
    </form>
  );
}

const externalKinds: { kind: DestinationKind; label: string }[] = [
  { kind: "drive", label: "A drive plugged into this machine" },
  { kind: "smb", label: "A Windows or NAS share (SMB)" },
  { kind: "nfs", label: "An NFS share" },
  { kind: "folder", label: "A folder where a drive or share is already mounted" },
];

/** ExternalForm adds or replaces the drive or share Backup Destination. */
function ExternalForm({
  filesystems,
  current,
  onCancel,
  done,
}: {
  filesystems: string[];
  current?: Destination;
  onCancel: () => void;
  done: Done;
}) {
  const [kind, setKind] = React.useState<DestinationKind>(current?.kind ?? "drive");
  const kindId = React.useId();
  const fsId = React.useId();
  const same = current?.kind === kind;
  return (
    <DestinationForm
      name="external"
      onCancel={onCancel}
      onSaved={() => done("The Hub reached it, checked it and will back up there every night.")}
    >
      <div className="flex flex-col gap-2">
        <Label htmlFor={kindId}>What is it?</Label>
        <Select id={kindId} name="kind" value={kind} onChange={(e) => setKind(e.target.value as DestinationKind)}>
          {externalKinds.map((k) => (
            <option key={k.kind} value={k.kind}>
              {k.label}
            </option>
          ))}
        </Select>
      </div>
      {/* Only the fields of the kind picked are sent. Keyed by kind so each starts from what is saved. */}
      <React.Fragment key={kind}>
        {kind === "drive" && (
          <>
            <Field
              label="Drive label"
              name="label"
              defaultValue={same ? current?.label : ""}
              hint="The drive's name, as your computer shows it."
            />
            <div className="flex flex-col gap-2">
              <Label htmlFor={fsId}>Filesystem</Label>
              <Select id={fsId} name="filesystem" defaultValue={(same && current?.filesystem) || "exfat"}>
                {filesystems.map((f) => (
                  <option key={f} value={f}>
                    {f}
                  </option>
                ))}
              </Select>
            </div>
          </>
        )}
        {kind === "smb" && (
          <>
            <Field label="Server" name="server" defaultValue={same ? current?.server : ""} />
            <Field label="Share" name="share" defaultValue={same ? current?.share : ""} />
            <Field label="User name" name="username" defaultValue={same ? current?.username : ""} />
            <Field
              label="Password"
              name="password"
              type="password"
              optional={same}
              hint={same ? "Leave empty to keep the saved password." : undefined}
            />
          </>
        )}
        {kind === "nfs" && (
          <>
            <Field label="Server" name="server" defaultValue={same ? current?.server : ""} />
            <Field
              label="Exported folder"
              name="share"
              defaultValue={same ? current?.share : ""}
              hint="Such as /srv/backups."
            />
          </>
        )}
        {kind === "folder" && (
          <Field
            label="Folder"
            name="path"
            defaultValue={same ? current?.path : ""}
            hint="Such as /mnt/backups, on this machine."
          />
        )}
      </React.Fragment>
    </DestinationForm>
  );
}

/** BucketForm adds or replaces the S3-compatible bucket Backup Destination. */
function BucketForm({
  current,
  onCancel,
  done,
}: {
  current?: Destination;
  onCancel: () => void;
  done: Done;
}) {
  return (
    <DestinationForm
      name="bucket"
      onCancel={onCancel}
      onSaved={() => done("The Hub reached the bucket, checked it and will back up there every night.")}
    >
      <input type="hidden" name="kind" value="s3" />
      <Field
        label="Endpoint"
        name="endpoint"
        defaultValue={current?.endpoint}
        hint="Your provider's S3 address, such as https://s3.us-west-004.backblazeb2.com."
      />
      <Field label="Bucket" name="bucket" defaultValue={current?.bucket} hint="Create it with your provider first." />
      <Field label="Folder in the bucket" name="prefix" defaultValue={current?.prefix ?? "ollinone"} optional />
      <Field label="Region" name="region" defaultValue={current?.region} optional />
      <Field label="Access key id" name="accessKeyId" defaultValue={current?.accessKeyId} />
      <Field
        label="Secret access key"
        name="secretAccessKey"
        type="password"
        optional={!!current}
        hint={current ? "Leave empty to keep the saved key." : undefined}
      />
    </DestinationForm>
  );
}

const backupKinds: Record<Backup["kind"], string> = {
  nightly: "Nightly",
  "on-demand": "On demand",
  "pre-update": "Just before an update",
};

/** BackupItem is one backup on the Hub's disk, from which an App can be restored. */
function BackupItem({
  backup: b,
  names,
  done,
}: {
  backup: Backup;
  names: Map<string, string>;
  done: Done;
}) {
  const [app, setApp] = React.useState(b.apps[0] ?? "");
  const pickId = React.useId();
  const name = names.get(app) ?? app;
  const restore = useAction(async () => {
    await api.restoreApp(b.id, app);
    await done(`${name} was restored to the backup of ${when(b.takenAt)}.`);
  });
  return (
    <li className="flex flex-col gap-3 px-4 py-3">
      <div>
        <p className="font-semibold">{when(b.takenAt)}</p>
        <p className="text-sm text-muted-foreground">
          {backupKinds[b.kind] ?? b.kind} · {b.apps.length} App{b.apps.length === 1 ? "" : "s"} ·{" "}
          <span className="font-mono">{b.id.slice(0, 8)}</span>
        </p>
      </div>
      {b.apps.length > 0 && (
        <div className="flex flex-col gap-2 sm:flex-row sm:items-start">
          <label htmlFor={pickId} className="sr-only">
            App to restore from the backup of {when(b.takenAt)}
          </label>
          <Select id={pickId} value={app} onChange={(e) => setApp(e.target.value)} className="sm:max-w-64 sm:flex-1">
            {b.apps.map((id) => (
              <option key={id} value={id}>
                {names.get(id) ?? id}
              </option>
            ))}
          </Select>
          <ConfirmButton
            label="Restore this App"
            question={`Restore ${name} to this backup? Its data now will be replaced by the backup's.`}
            confirmLabel={`Restore ${name}`}
            pending={restore.pending}
            onConfirm={restore.run}
            size="default"
          />
        </div>
      )}
      {restore.error && <Alert variant="destructive">{restore.error}</Alert>}
    </li>
  );
}
