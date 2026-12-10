import { CheckCircle2, ExternalLink, PackageOpen, RotateCw, Search, Smartphone } from "lucide-react";
import * as React from "react";
import { Link, useLocation, useParams, useSearchParams } from "react-router";

import { api, type InstalledApp, type ShopApp, type ShopQuery } from "@/api";
import { SourceBadge, Tag } from "@/components/app-badges";
import { AppIcon } from "@/components/app-icon";
import { BackLink, PageHeader } from "@/components/page-header";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Working } from "@/components/working";
import { needsList } from "@/lib/app-format";
import { type SettingDraft, settingDraft, settingValues } from "@/lib/app-settings";
import { shopQuery, shopSearch } from "@/lib/shop-query";
import { useAction } from "@/lib/use-action";
import { cn } from "@/lib/utils";
import { errorText } from "@/session";

type Listing =
  | { state: "loading" }
  | { state: "loaded"; apps: ShopApp[]; categories: string[] }
  | { state: "failed"; message: string };

const selectClass =
  "h-11 min-w-0 cursor-pointer rounded-full border-2 border-input bg-card px-4 text-[15px] font-semibold text-foreground outline-none focus-visible:border-ring focus-visible:ring-4 focus-visible:ring-ring/25";

/**
 * ShopPage is the Shop: every App the two Sources list, as a grid to
 * search and filter, each leading to its App page. The filters live in
 * the page address, so Back from an App page returns to the same view.
 */
export function ShopPage() {
  const [params, setParams] = useSearchParams();
  const query = shopQuery(params);
  const search = shopSearch(query);
  const [typed, setTyped] = React.useState(query.q);
  const [listing, setListing] = React.useState<Listing>({ state: "loading" });
  const [categories, setCategories] = React.useState<string[]>([]);
  const [reload, setReload] = React.useState(0);
  const refresh = useAction(async () => {
    // A Source that could not be fetched keeps what it listed before.
    try {
      await api.refreshShop();
    } finally {
      setReload((n) => n + 1);
    }
  });

  const setQuery = React.useCallback(
    (change: Partial<typeof query>) => setParams(shopSearch({ ...shopQuery(params), ...change }), { replace: true }),
    [params, setParams],
  );

  // Back and Forward can change the search under the field.
  React.useEffect(() => setTyped((t) => (t.trim() === query.q ? t : query.q)), [query.q]);

  // Searching waits for a pause in typing.
  React.useEffect(() => {
    if (typed.trim() === query.q) return;
    const t = setTimeout(() => setQuery({ q: typed.trim() }), 250);
    return () => clearTimeout(t);
  }, [typed, query.q, setQuery]);

  React.useEffect(() => {
    let cancelled = false;
    setListing((l) => (l.state === "loaded" ? l : { state: "loading" }));
    api
      .shop(shopQuery(new URLSearchParams(search)))
      .then(({ apps, categories }) => {
        if (cancelled) return;
        setListing({ state: "loaded", apps, categories });
        setCategories(categories);
      })
      .catch((err) => !cancelled && setListing({ state: "failed", message: errorText(err) }));
    return () => {
      cancelled = true;
    };
  }, [search, reload]);

  const filtered = query.q !== "" || query.category !== "" || query.source !== "";
  // The category in the address shows even before the list of categories arrives.
  const categoryOptions = query.category && !categories.includes(query.category) ? [query.category, ...categories] : categories;

  return (
    <div>
      <PageHeader
        title="Shop"
        lede="Apps from the Official Source are reviewed by OllinOne. Apps from the Community Source pass automated checks but nobody at OllinOne has reviewed them. The Shop refreshes both Sources on its own."
        actions={
          <Button variant="secondary" size="sm" onClick={() => void refresh.run()} disabled={refresh.pending}>
            <RotateCw className={cn("size-4", refresh.pending && "animate-spin")} aria-hidden="true" />
            {refresh.pending ? "Refreshing…" : "Refresh"}
          </Button>
        }
      />

      <div className="mb-5 flex flex-col gap-3">
        <div className="flex min-h-13 items-center gap-2.5 rounded-full border-2 border-border bg-card px-5 focus-within:border-ring focus-within:ring-4 focus-within:ring-ring/25">
          <Search className="size-5 shrink-0 text-muted-foreground" aria-hidden="true" />
          <label htmlFor="shop-search" className="sr-only">
            Search the Shop
          </label>
          <input
            id="shop-search"
            type="search"
            value={typed}
            onChange={(e) => setTyped(e.target.value)}
            placeholder="Search by name"
            className="min-h-11 min-w-0 flex-1 bg-transparent text-[17px] outline-none placeholder:text-muted-foreground"
          />
        </div>
        <div className="flex flex-wrap gap-2">
          <label htmlFor="shop-category" className="sr-only">
            Category
          </label>
          <select
            id="shop-category"
            className={cn(selectClass, "w-full sm:w-auto")}
            value={query.category}
            onChange={(e) => setQuery({ category: e.target.value })}
          >
            <option value="">All categories</option>
            {categoryOptions.map((c) => (
              <option key={c} value={c}>
                {c}
              </option>
            ))}
          </select>
          <SourceFilter value={query.source} onChange={(source) => setQuery({ source })} />
        </div>
      </div>

      {refresh.error && (
        <Alert variant="destructive" className="mb-4">
          The Shop could not refresh every Source. {refresh.error}
        </Alert>
      )}

      {listing.state === "loading" && <LoadingShop />}
      {listing.state === "failed" && (
        <div className="flex flex-col items-start gap-3">
          <Alert variant="destructive">The Shop could not be loaded. {listing.message}</Alert>
          <Button variant="secondary" onClick={() => setReload((n) => n + 1)}>
            <RotateCw aria-hidden="true" />
            Try again
          </Button>
        </div>
      )}
      {listing.state === "loaded" && listing.apps.length === 0 && (
        <Card className="flex flex-col items-center gap-2 p-8 text-center">
          <PackageOpen className="size-9 text-primary" aria-hidden="true" />
          <p className="font-display text-lg font-black">{filtered ? "No App matches" : "The Shop is empty for now"}</p>
          <p className="text-muted-foreground">
            {filtered ? "Try another search or filter." : "No Source lists any Apps yet. Try Refresh in a while."}
          </p>
        </Card>
      )}
      {listing.state === "loaded" && listing.apps.length > 0 && (
        <ul className="grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-3" aria-label="Apps in the Shop">
          {listing.apps.map((a) => (
            <li key={a.id}>
              <ShopCard app={a} search={search} />
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

type SourceChoice = NonNullable<ShopQuery["source"]>;

const sources = [
  { value: "", label: "All" },
  { value: "official", label: "Official" },
  { value: "community", label: "Community (unreviewed)" },
] as const;

/** SourceFilter picks which Source the Shop shows: both, or one. */
function SourceFilter({ value, onChange }: { value: SourceChoice; onChange: (v: SourceChoice) => void }) {
  return (
    <div role="radiogroup" aria-label="Source" className="flex h-11 w-full rounded-full border-2 border-input bg-card p-0.5 sm:w-auto">
      {sources.map((s) => (
        <button
          key={s.value}
          type="button"
          role="radio"
          aria-checked={value === s.value}
          onClick={() => onChange(s.value)}
          className={cn(
            "flex-1 cursor-pointer rounded-full px-3 text-sm whitespace-nowrap font-semibold outline-none focus-visible:ring-4 focus-visible:ring-ring/40",
            value === s.value ? "bg-primary text-primary-foreground" : "text-foreground hover:bg-secondary",
          )}
        >
          {s.label}
        </button>
      ))}
    </div>
  );
}

function ShopCard({ app, search }: { app: ShopApp; search: string }) {
  return (
    <Link
      to={encodeURIComponent(app.id)}
      state={{ shop: search }}
      className="flex h-full flex-col gap-3 rounded-2xl border-2 border-border bg-card p-4 outline-none transition-colors hover:border-primary/50 focus-visible:ring-4 focus-visible:ring-ring/40"
    >
      <div className="flex items-start gap-3">
        <AppIcon id={app.id} name={app.name} src={app.icon} className="size-14 rounded-2xl [&_span]:text-2xl" />
        <div className="min-w-0 flex-1">
          <p className="truncate font-display text-lg leading-tight font-black">{app.name}</p>
          <p className="truncate text-sm text-muted-foreground">{app.author}</p>
          <SourceBadge unreviewed={app.unreviewed} className="mt-1.5" />
        </div>
      </div>
      <p className="line-clamp-2 flex-1 text-[15px] leading-snug text-muted-foreground">{app.description}</p>
      <div className="flex flex-wrap gap-1.5">
        {app.category && <Tag>{app.category}</Tag>}
        {app.installed && (
          <Tag className="bg-primary text-primary-foreground">
            <CheckCircle2 aria-hidden="true" />
            Installed
          </Tag>
        )}
        {!app.installed && app.keptData && <Tag>App Data kept</Tag>}
      </div>
    </Link>
  );
}

function LoadingShop() {
  return (
    <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-3" role="status" aria-label="Loading the Shop">
      {Array.from({ length: 6 }, (_, i) => (
        <div key={i} className="h-44 animate-pulse rounded-2xl bg-muted" />
      ))}
    </div>
  );
}

/** ShopAppPage is an App's page in the Shop: everything an Admin decides by, and installing it. */
export function ShopAppPage() {
  const { id = "" } = useParams();
  const location = useLocation();
  const from = (location.state as { shop?: string } | null)?.shop;
  const back = { to: "/settings/shop" + (from ? `?${from}` : ""), label: "Shop" };
  const [app, setApp] = React.useState<ShopApp | null>(null);
  const [error, setError] = React.useState("");
  const load = React.useCallback(() => {
    setError("");
    api
      .shopApp(id)
      .then(({ app }) => setApp(app))
      .catch((err) => setError(errorText(err)));
  }, [id]);
  React.useEffect(load, [load]);
  // The App's page opens at its top, not wherever the Shop was scrolled to.
  React.useEffect(() => window.scrollTo(0, 0), [id]);

  if (error) {
    return (
      <div>
        <PageHeader back={back} title="App not found" />
        <Alert variant="destructive">{error}</Alert>
      </div>
    );
  }
  if (!app) {
    return (
      <div role="status" aria-label="Loading the App">
        <PageHeader back={back} title={<span className="block h-8 w-40 animate-pulse rounded-full bg-muted" />} />
        <div className="h-64 animate-pulse rounded-2xl bg-muted" />
      </div>
    );
  }

  const needs = needsList(app.needs);
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-2">
        <BackLink {...back} />
        <div className="flex items-center gap-4">
          <AppIcon id={app.id} name={app.name} src={app.icon} />
          <div className="min-w-0">
            <h2 className="font-display text-[26px] leading-8 font-black tracking-tight break-words">{app.name}</h2>
            <p className="text-muted-foreground">
              {app.author} · version {app.version}
            </p>
            <div className="mt-1.5 flex flex-wrap gap-1.5">
              <SourceBadge unreviewed={app.unreviewed} />
              {app.category && <Tag>{app.category}</Tag>}
            </div>
          </div>
        </div>
      </div>

      {app.unreviewed && (
        <div role="note" className="rounded-2xl border-2 border-shape-a bg-card px-4 py-3 leading-snug">
          <p className="font-bold">Not reviewed by OllinOne</p>
          <p className="text-muted-foreground">
            This App comes from the Community Source. It passed OllinOne's automated checks, but nobody at OllinOne has
            reviewed it. Install it only if you trust {app.author}.
          </p>
        </div>
      )}

      <InstallCard key={app.id} app={app} onInstalled={load} />

      <p className="max-w-prose text-[17px] leading-relaxed whitespace-pre-line">{app.description}</p>

      {app.screenshots.length > 0 && (
        <section aria-label="Screenshots">
          <ul className="-mx-4 flex snap-x snap-mandatory gap-3 overflow-x-auto px-4 pb-2 md:mx-0 md:px-0">
            {app.screenshots.map((src, i) => (
              <li key={src} className="shrink-0 snap-start">
                <a href={src} target="_blank" rel="noreferrer" className="block rounded-2xl outline-none focus-visible:ring-4 focus-visible:ring-ring/40">
                  <img
                    src={src}
                    alt={`Screenshot ${i + 1} of ${app.name}`}
                    loading="lazy"
                    className="h-64 w-auto max-w-[85vw] rounded-2xl border-2 border-border bg-card object-contain sm:h-80"
                  />
                </a>
              </li>
            ))}
          </ul>
        </section>
      )}

      <section aria-labelledby="details">
        <h3 id="details" className="mb-2 font-display text-lg font-extrabold">
          Details
        </h3>
        <dl className="divide-y-2 divide-border rounded-2xl border-2 border-border bg-card">
          <Detail label="Version">{app.version}</Detail>
          <Detail label="App Author">{app.author}</Detail>
          <Detail label="License">{app.license}</Detail>
          <Detail label="Category">{app.category || "None"}</Detail>
          <Detail label="Source">{app.unreviewed ? "Community Source (unreviewed)" : "Official Source (reviewed by OllinOne)"}</Detail>
          <Detail label="Needs from the Core">
            {needs.length === 0 ? (
              "Nothing"
            ) : (
              <ul className="flex flex-col gap-0.5">
                {needs.map((n) => (
                  <li key={n}>{n}</li>
                ))}
              </ul>
            )}
          </Detail>
          <Detail label="Sister App">
            {app.sisterApp ? (
              <span className="flex flex-col gap-1">
                <span className="flex items-center gap-1.5">
                  <Smartphone className="size-4 text-primary" aria-hidden="true" />
                  Yes: pair a phone with it once {app.name} is installed.
                </span>
                <span className="flex flex-wrap gap-3">
                  {app.sisterApp.appStore && <StoreLink href={app.sisterApp.appStore}>App Store</StoreLink>}
                  {app.sisterApp.playStore && <StoreLink href={app.sisterApp.playStore}>Google Play</StoreLink>}
                </span>
              </span>
            ) : (
              "None"
            )}
          </Detail>
        </dl>
      </section>
    </div>
  );
}

function Detail({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="flex flex-col gap-0.5 px-4 py-3 sm:flex-row sm:gap-4">
      <dt className="text-sm font-semibold text-muted-foreground sm:w-44 sm:shrink-0 sm:pt-0.5">{label}</dt>
      <dd className="min-w-0 break-words">{children}</dd>
    </div>
  );
}

function StoreLink({ href, children }: { href: string; children: React.ReactNode }) {
  return (
    <a href={href} target="_blank" rel="noopener noreferrer" className="inline-flex items-center gap-1 font-semibold text-link hover:underline">
      {children}
      <ExternalLink className="size-3.5" aria-hidden="true" />
    </a>
  );
}

/**
 * InstallCard installs the App, asking first for the settings its App
 * Package declares. Installing can take minutes while the Hub fetches the
 * App and sets up its App Data, so it says so while it works.
 */
function InstallCard({ app, onInstalled }: { app: ShopApp; onInstalled: () => void }) {
  const [draft, setDraft] = React.useState<SettingDraft>(() => settingDraft(app.settings));
  const [installed, setInstalled] = React.useState<{ app: InstalledApp; keptData: boolean } | null>(null);
  const install = useAction(async () => {
    const { app: done } = await api.install(app.id, settingValues(app.settings, draft));
    setInstalled({ app: done, keptData: app.keptData });
    onInstalled();
  });

  if (installed) {
    return (
      <Card className="flex flex-col gap-3 p-5">
        <p className="flex items-center gap-2 font-display text-lg font-black">
          <CheckCircle2 className="size-6 text-primary" aria-hidden="true" />
          {installed.app.name} is installed
        </p>
        <p className="text-muted-foreground">
          {installed.keptData ? "It picked up the App Data it kept. " : ""}Every User it is open to finds it on their home screen.
        </p>
        <div className="flex flex-wrap gap-2">
          <Button asChild>
            <a href={installed.app.url}>
              Open {installed.app.name}
              <ExternalLink aria-hidden="true" />
            </a>
          </Button>
          <Button asChild variant="secondary">
            <Link to={`/settings/apps/${encodeURIComponent(installed.app.id)}`}>Manage it</Link>
          </Button>
        </div>
      </Card>
    );
  }
  if (app.installed) {
    return (
      <Card className="flex flex-wrap items-center gap-3 p-5">
        <p className="mr-auto flex items-center gap-2 font-semibold">
          <CheckCircle2 className="size-5 text-primary" aria-hidden="true" />
          Installed on this Hub
        </p>
        <Button asChild variant="secondary">
          <Link to={`/settings/apps/${encodeURIComponent(app.id)}`}>Manage it</Link>
        </Button>
      </Card>
    );
  }
  return (
    <Card className="p-5">
      <form
        className="flex flex-col gap-4"
        onSubmit={(e) => {
          e.preventDefault();
          void install.run();
        }}
      >
        {app.keptData && (
          <Alert>{app.name} kept its App Data when it was Uninstalled: installing it again picks it back up.</Alert>
        )}
        {app.settings.length > 0 && (
          <fieldset className="flex flex-col gap-4" disabled={install.pending}>
            <legend className="mb-1 font-display text-lg font-extrabold">Settings for {app.name}</legend>
            {app.settings.map((s) => {
              const fieldId = `setting-${s.key}`;
              const value = draft[s.key];
              if (s.type === "boolean") {
                return (
                  <label key={s.key} htmlFor={fieldId} className="flex min-h-11 cursor-pointer items-center gap-3 font-semibold">
                    <input
                      id={fieldId}
                      type="checkbox"
                      className="size-5 accent-primary"
                      checked={value === true}
                      onChange={(e) => setDraft({ ...draft, [s.key]: e.target.checked })}
                    />
                    {s.label}
                  </label>
                );
              }
              return (
                <div key={s.key} className="flex flex-col gap-2">
                  <Label htmlFor={fieldId}>
                    {s.label}
                    {!s.required && <span className="font-normal text-muted-foreground"> (optional)</span>}
                  </Label>
                  <Input
                    id={fieldId}
                    type={s.type === "secret" ? "password" : s.type === "number" ? "number" : "text"}
                    step={s.type === "number" ? "any" : undefined}
                    autoComplete="off"
                    required={s.required}
                    value={typeof value === "string" ? value : ""}
                    onChange={(e) => setDraft({ ...draft, [s.key]: e.target.value })}
                  />
                </div>
              );
            })}
          </fieldset>
        )}
        {install.pending && (
          <Working>
            Installing {app.name}: fetching it and setting up its App Data. This can take a few minutes, so keep this page
            open.
          </Working>
        )}
        {install.error && <Alert variant="destructive">{install.error}</Alert>}
        <Button type="submit" size="lg" className="w-full sm:w-auto sm:self-start" disabled={install.pending}>
          {install.pending ? "Installing…" : `Install ${app.name}`}
        </Button>
      </form>
    </Card>
  );
}
