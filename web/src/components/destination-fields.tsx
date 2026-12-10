import * as React from "react";

import type { Destination, DestinationKind } from "@/api";
import { Select } from "@/components/section-page";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";

// The fields that reach a Backup Destination, shared by the Backups screen,
// which adds one, and a Hub Restore, which reads one.

/** Field is a labelled text box, with a hint below it. */
export function Field({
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

/** externalKinds are the kinds of drive or share a Backup Destination can be. */
export const externalKinds: { kind: DestinationKind; label: string }[] = [
  { kind: "drive", label: "A drive plugged into this machine" },
  { kind: "smb", label: "A Windows or NAS share (SMB)" },
  { kind: "nfs", label: "An NFS share" },
  { kind: "folder", label: "A folder where a drive or share is already mounted" },
];

/** ExternalFields are the fields of a drive or share of kind; current is the one already set up, if any. */
export function ExternalFields({
  kind,
  filesystems,
  current,
}: {
  kind: DestinationKind;
  filesystems: string[];
  current?: Destination;
}) {
  const fsId = React.useId();
  const same = current?.kind === kind;
  return (
    // Keyed by kind so each starts from what is saved.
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
  );
}

/** BucketFields are the fields of an S3-compatible bucket; current is the one already set up, if any. */
export function BucketFields({ current }: { current?: Destination }) {
  return (
    <>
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
    </>
  );
}
