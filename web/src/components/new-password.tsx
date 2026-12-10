import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";

/** NewPasswordFields asks for a new password twice; newPassword reads them. */
export function NewPasswordFields({ label = "Password", autoFocus = false }: { label?: string; autoFocus?: boolean }) {
  return (
    <>
      <Label htmlFor="new-password" className="mt-2">
        {label}
      </Label>
      <Input
        id="new-password"
        name="newPassword"
        type="password"
        autoComplete="new-password"
        minLength={12}
        required
        autoFocus={autoFocus}
        aria-describedby="new-password-hint"
      />
      <p id="new-password-hint" className="text-sm text-muted-foreground">
        At least 12 characters.
      </p>
      <Label htmlFor="new-password-again">{label} again</Label>
      <Input
        id="new-password-again"
        name="newPasswordAgain"
        type="password"
        autoComplete="new-password"
        minLength={12}
        required
      />
    </>
  );
}

/** newPassword is the password typed into NewPasswordFields, if both match. */
export function newPassword(d: FormData): string {
  const password = String(d.get("newPassword"));
  if (password !== String(d.get("newPasswordAgain"))) throw new Error("The two new passwords are not the same.");
  return password;
}
