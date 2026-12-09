import "./index.css";

import * as React from "react";
import { createRoot } from "react-dom/client";
import { BrowserRouter, Route, Routes } from "react-router";

import { AppShell } from "@/components/app-shell";
import { AppPage, AppsPage } from "@/routes/apps";
import { FlowLegacy, LegacyRoute, NotFound, SignedIn } from "@/routes/gates";
import { Launcher } from "@/routes/launcher";
import { SettingsLayout, SettingsOverview, SettingsSection } from "@/routes/settings";
import { ShopAppPage, ShopPage } from "@/routes/shop";
import { AppSignInPage, SignInPage } from "@/routes/sign-in";
import { SessionProvider } from "@/session";

function App() {
  return (
    <Routes>
      {/* Full-screen flows. */}
      <Route path="/sign-in" element={<SignInPage />} />
      <Route path="/app-sign-in" element={<AppSignInPage />} />
      <Route path="/setup" element={<FlowLegacy screen="setup" />} />
      <Route path="/join" element={<FlowLegacy screen="join" />} />
      <Route path="/reset-password" element={<FlowLegacy screen="reset-password" />} />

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
          <Route path="apps" element={<AppsPage />} />
          <Route path="apps/:id" element={<AppPage />} />
          <Route path="shop" element={<ShopPage />} />
          <Route path="shop/:id" element={<ShopAppPage />} />
          <Route path=":section" element={<SettingsSection />} />
        </Route>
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
