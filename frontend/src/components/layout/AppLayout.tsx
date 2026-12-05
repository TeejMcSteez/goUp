import { useState, useCallback, Suspense } from "react";
import Header from "../Header";
import Navigation from "./Navigation";
import MobileTabNav from "./MobileTabNav";
import ChunkErrorBoundary from "./ChunkErrorBoundary";
import ServerDownBanner from "./ServerDownBanner";
import WindowScrollButton from "./WindowScrollButton";
import { VIEWS, KEY_MAP, adjacentTab } from "./viewRegistry";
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
  const serverDown = useLiveUpdates() === "closed";
  const networkOnline = navigator.onLine;

  const handleTabChange = useCallback((tab: string) => {
    localStorage.setItem("activeTab", tab);
    setActiveTab(tab);
  }, []);

  useTabKeyboardNav(activeTab, handleTabChange, KEY_MAP);
  useSwipeNav(
    () => handleTabChange(adjacentTab(activeTab, -1)),
    () => handleTabChange(adjacentTab(activeTab, 1)),
  );

  const ActiveView = VIEWS[activeTab] ?? VIEWS.overview;

  return (
    <div className="flex flex-col min-h-screen w-full">
      <Header />
      <Navigation activeTab={activeTab} onTabChange={handleTabChange} />
      <main
        className="flex-1 max-w-350 w-full mx-auto p-4 pb-24 md:p-6 md:pb-24 lg:p-6 xl:p-8 animate-fade-in"
        role="tabpanel"
        id={`${activeTab}-panel`}
        aria-labelledby={`${activeTab}-tab`}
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
      <MobileTabNav activeTab={activeTab} onTabChange={handleTabChange} />
      <WindowScrollButton />
    </div>
  );
}
