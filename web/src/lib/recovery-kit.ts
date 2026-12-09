/** recoveryKitText is the Recovery Kit as a text file to download. */
export function recoveryKitText(code: string, diskKey?: string, backupKey?: string): string {
  const lines = [
    "OllinOne Recovery Kit",
    "",
    `Hub: ${location.host}`,
    `Created: ${new Date().toISOString().slice(0, 10)}`,
    "",
  ];
  if (code) lines.push("Emergency Admin recovery code:", code);
  else lines.push("Emergency Admin recovery code: keep the one from your earlier Recovery Kit.");
  if (backupKey) lines.push("", "Backup encryption key (opens your backups; type it exactly as printed):", backupKey);
  if (diskKey) lines.push("", "Disk recovery key (unlocks the data disk if the machine cannot):", diskKey);
  lines.push("", "Keep this outside the Hub, somewhere safe. Anyone holding it can take over your Hub.");
  return lines.join("\n");
}

/** download saves text as a file named filename. */
export function download(filename: string, text: string) {
  const url = URL.createObjectURL(new Blob([text], { type: "text/plain" }));
  const a = document.createElement("a");
  a.href = url;
  a.download = filename;
  a.click();
  URL.revokeObjectURL(url);
}
