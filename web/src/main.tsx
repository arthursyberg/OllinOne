import "./index.css";

import * as React from "react";
import { createRoot } from "react-dom/client";
import { BrowserRouter, Route, Routes } from "react-router";

import { AppShell } from "@/components/app-shell";
import { FlowLegacy, LegacyRoute, NotFound, SignedIn } from "@/routes/gates";
import { JoinPage, ResetPasswordPage } from "@/routes/join";
import { Launcher } from "@/routes/launcher";
import { PairingPage } from "@/routes/pairing";
import { RestrictionsPage } from "@/routes/restrictions";
import { SecurityPage } from "@/routes/security";
import { SettingsLayout, SettingsOverview, SettingsSection } from "@/routes/settings";
import { AppSignInPage, SignInPage } from "@/routes/sign-in";
import { UsersPage } from "@/routes/users";
import { SessionProvider } from "@/session";

function App() {
  return (
    <Routes>
      {/* Full-screen flows. */}
      <Route path="/sign-in" element={<SignInPage />} />
      <Route path="/app-sign-in" element={<AppSignInPage />} />
      <Route path="/setup" element={<FlowLegacy screen="setup" />} />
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
          <Route path="users" element={<UsersPage />} />
          <Route path="restrictions" element={<RestrictionsPage />} />
          <Route path=":section" element={<SettingsSection />} />
        </Route>
        <Route path="security" element={<SecurityPage />} />
        <Route path="legacy/:screen" element={<LegacyRoute />} />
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
