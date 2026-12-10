import "./index.css";

import * as React from "react";
import { createRoot } from "react-dom/client";
import { BrowserRouter, Navigate, Route, Routes } from "react-router";

import { AppShell } from "@/components/app-shell";
import { Loading } from "@/components/flow-screen";
import { screen } from "@/lib/lazy-screen";
import { NotFound, SignedIn } from "@/routes/gates";
import { Launcher } from "@/routes/launcher";
import { SettingsLayout, SettingsOverview } from "@/routes/settings";
import { AppSignInPage, SignInPage } from "@/routes/sign-in";
import { SessionProvider } from "@/session";

// What everyone opens comes with the page; each other screen is fetched
// when it first opens.
const AlertsPage = screen(() => import("@/routes/alerts-page"), "AlertsPage");
const AppPage = screen(() => import("@/routes/apps"), "AppPage");
const AppsPage = screen(() => import("@/routes/apps"), "AppsPage");
const BackupsPage = screen(() => import("@/routes/backups-page"), "BackupsPage");
const JoinPage = screen(() => import("@/routes/join"), "JoinPage");
const PairingPage = screen(() => import("@/routes/pairing"), "PairingPage");
const RecoveryKitPage = screen(() => import("@/routes/recovery-kit"), "RecoveryKitPage");
const ResetPasswordPage = screen(() => import("@/routes/join"), "ResetPasswordPage");
const RestrictionsPage = screen(() => import("@/routes/restrictions"), "RestrictionsPage");
const SecurityPage = screen(() => import("@/routes/security"), "SecurityPage");
const SetupPage = screen(() => import("@/routes/setup"), "SetupPage");
const ShopAppPage = screen(() => import("@/routes/shop"), "ShopAppPage");
const ShopPage = screen(() => import("@/routes/shop"), "ShopPage");
const SshPage = screen(() => import("@/routes/ssh"), "SshPage");
const TunnelChangePage = screen(() => import("@/routes/tunnel-change"), "TunnelChangePage");
const TunnelPage = screen(() => import("@/routes/tunnel"), "TunnelPage");
const TunnelRepairPage = screen(() => import("@/routes/tunnel-repair"), "TunnelRepairPage");
const UpdatesPage = screen(() => import("@/routes/updates-page"), "UpdatesPage");
const UsersPage = screen(() => import("@/routes/users"), "UsersPage");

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
        <React.Suspense fallback={<Loading />}>
          <App />
        </React.Suspense>
      </BrowserRouter>
    </SessionProvider>
  </React.StrictMode>,
);
