import { useState, useCallback, Suspense } from "react";
import Header from "../Header";
import Navigation from "./Navigation";
import MobileTabNav from "./MobileTabNav";
import ChunkErrorBoundary from "./ChunkErrorBoundary";
import ServerDownBanner from "./ServerDownBanner";
import WindowScrollButton from "./WindowScrollButton";
import { VIEWS, TABS, KEY_MAP, adjacentTab } from "./viewRegistry";
import useLiveUpdates from "../../hooks/useLiveUpdates";
import { useTabKeyboardNav } from "../../hooks/useTabKeyboardNav";
import { useSwipeNav } from "../../hooks/useSwipeNav";

const SPINNER = (
  <div className="flex items-center justify-center py-24">
    <div className="w-6 h-6 rounded-full border-2 border-primary/20 border-t-primary animate-spin" />
  </div>
);

export default function AppLayout() {
  const [activeTab, setActiveTab] = useState(() => {
    return localStorage.getItem("activeTab") ?? "overview";
  });
  // Only tabs in TABS can render, so a share link can't reach Settings
  // through a remembered tab or a navigate event.
  const visibleTab = TABS.some((t) => t.id === activeTab)
    ? activeTab
    : "overview";
  const serverDown = useLiveUpdates() === "closed";
  const networkOnline = navigator.onLine;

  const handleTabChange = useCallback((tab: string) => {
    localStorage.setItem("activeTab", tab);
    setActiveTab(tab);
  }, []);

  useTabKeyboardNav(visibleTab, handleTabChange, KEY_MAP);
  useSwipeNav(
    () => handleTabChange(adjacentTab(visibleTab, -1)),
    () => handleTabChange(adjacentTab(visibleTab, 1)),
  );

  const ActiveView = VIEWS[visibleTab];

  return (
    <div className="flex flex-col min-h-screen w-full">
      <Header />
      <Navigation activeTab={visibleTab} onTabChange={handleTabChange} />
      <main
        className="flex-1 max-w-350 w-full mx-auto p-4 pb-24 md:p-6 md:pb-24 lg:p-6 xl:p-8 animate-fade-in"
        role="tabpanel"
        id={`${visibleTab}-panel`}
        aria-labelledby={`${visibleTab}-tab`}
      >
        <ChunkErrorBoundary resetKey={serverDown}>
          <Suspense fallback={SPINNER}>
            {serverDown ? (
              <ServerDownBanner networkOnline={networkOnline} />
            ) : (
              <ActiveView />
            )}
          </Suspense>
        </ChunkErrorBoundary>
      </main>
      <MobileTabNav activeTab={visibleTab} onTabChange={handleTabChange} />
      <WindowScrollButton />
    </div>
  );
}
