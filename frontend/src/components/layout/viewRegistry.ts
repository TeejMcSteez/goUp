import { lazy, type ComponentType } from "react";
import { IS_SHARED_VIEW } from "../../lib/share";

const nullModule: { default: ComponentType } = { default: () => null };
const RELOAD_KEY = "goup:chunk-reload";

function lazyView(loader: () => Promise<{ default: ComponentType }>) {
  return lazy(() =>
    loader()
      .then((mod) => {
        sessionStorage.removeItem(RELOAD_KEY);
        return mod;
      })
      .catch((err) => {
        // Stale chunk hash after a rebuild (old tab, new dist): reload once
        // to pick up the fresh index.html instead of rendering a blank view.
        if (!sessionStorage.getItem(RELOAD_KEY)) {
          sessionStorage.setItem(RELOAD_KEY, "1");
          window.location.reload();
          return new Promise<{ default: ComponentType }>(() => {});
        }
        console.error(err);
        return nullModule;
      }),
  );
}

export const VIEWS: Record<string, ComponentType> = {
  overview: lazyView(() => import("../views/OverviewView")),
  services: lazyView(() => import("../views/ServicesView")),
  analytics: lazyView(() => import("../views/AnalyticsView")),
  settings: lazyView(() => import("../views/SettingsView")),
};

export interface Tab {
  id: string;
  label: string;
  key: string;
}

// Ordered tab list — drives the desktop tab bar, mobile prev/next arrows,
// swipe navigation, and Ctrl/Cmd+number shortcuts.
const ALL_TABS: Tab[] = [
  { id: "overview", label: "Overview", key: "1" },
  { id: "services", label: "Services", key: "2" },
  { id: "analytics", label: "Analytics", key: "3" },
  { id: "settings", label: "Settings", key: "4" },
];

// A share link only gets the read-only views.
export const TABS: Tab[] = IS_SHARED_VIEW
  ? ALL_TABS.filter((t) => t.id !== "settings")
  : ALL_TABS;

export const KEY_MAP: Record<string, string> = Object.fromEntries(
  TABS.map((t) => [t.key, t.id]),
);

export function adjacentTab(current: string, dir: -1 | 1): string {
  const i = Math.max(
    0,
    TABS.findIndex((t) => t.id === current),
  );
  return TABS[(i + dir + TABS.length) % TABS.length].id;
}
