import "./index.css";

import * as React from "react";
import { createRoot } from "react-dom/client";
import { BrowserRouter, Navigate, Route, Routes } from "react-router";

import { AppShell } from "@/components/app-shell";
import { AlertsPage } from "@/routes/alerts-page";
import { BackupsPage } from "@/routes/backups-page";
import { AppPage, AppsPage } from "@/routes/apps";
import { NotFound, SignedIn } from "@/routes/gates";
import { JoinPage, ResetPasswordPage } from "@/routes/join";
import { Launcher } from "@/routes/launcher";
import { RecoveryKitPage } from "@/routes/recovery-kit";
import { PairingPage } from "@/routes/pairing";
import { RestrictionsPage } from "@/routes/restrictions";
import { SecurityPage } from "@/routes/security";
import { SettingsLayout, SettingsOverview } from "@/routes/settings";
import { SetupPage } from "@/routes/setup";
import { ShopAppPage, ShopPage } from "@/routes/shop";
import { AppSignInPage, SignInPage } from "@/routes/sign-in";
import { SshPage } from "@/routes/ssh";
import { TunnelPage } from "@/routes/tunnel";
import { UpdatesPage } from "@/routes/updates-page";
import { UsersPage } from "@/routes/users";
import { TunnelChangePage } from "@/routes/tunnel-change";
import { TunnelRepairPage } from "@/routes/tunnel-repair";
import { SessionProvider } from "@/session";

function App() {
  return (
    <Routes>
      {/* Full-screen flows. */}
      <Route path="/sign-in" element={<SignInPage />} />
      <Route path="/app-sign-in" element={<AppSignInPage />} />
      <Route path="/setup" element={<SetupPage />} />
      <Route
        path="/recovery-kit"
        element={
          <SignedIn>
            <RecoveryKitPage />
          </SignedIn>
        }
      />
      <Route path="/join" element={<JoinPage />} />
      <Route path="/reset-password" element={<ResetPasswordPage />} />
      <Route
        path="/pairing/:app"
        element={
          <SignedIn>
            <PairingPage />
          </SignedIn>
        }
      />
      <Route path="/tunnel-repair" element={<TunnelRepairPage />} />
      <Route path="/tunnel-change" element={<TunnelChangePage />} />

      {/* Everything a signed-in User sees, in the shell. */}
      <Route
        element={
          <SignedIn>
            <AppShell />
          </SignedIn>
        }
      >
        <Route index element={<Launcher />} />
        <Route path="settings" element={<SettingsLayout />}>
          <Route index element={<SettingsOverview />} />
          <Route path="backups" element={<BackupsPage />} />
          <Route path="updates" element={<UpdatesPage />} />
          <Route path="alerts" element={<AlertsPage />} />
          <Route path="apps" element={<AppsPage />} />
          <Route path="apps/:id" element={<AppPage />} />
          <Route path="shop" element={<ShopPage />} />
          <Route path="shop/:id" element={<ShopAppPage />} />
          <Route path="users" element={<UsersPage />} />
          <Route path="restrictions" element={<RestrictionsPage />} />
          <Route path="tunnel" element={<TunnelPage />} />
          <Route path="ssh" element={<SshPage />} />
          <Route path="*" element={<Navigate to="/settings" replace />} />
        </Route>
        <Route path="security" element={<SecurityPage />} />
      </Route>

      <Route path="*" element={<NotFound />} />
    </Routes>
  );
}

createRoot(document.getElementById("root")!).render(
  <React.StrictMode>
    <SessionProvider>
      <BrowserRouter>
        <App />
      </BrowserRouter>
    </SessionProvider>
  </React.StrictMode>,
);
