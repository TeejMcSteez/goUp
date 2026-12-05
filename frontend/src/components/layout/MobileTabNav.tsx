import { TABS, adjacentTab } from "./viewRegistry";

interface MobileTabNavProps {
  activeTab: string;
  onTabChange: (tab: string) => void;
}

const ARROW_BTN =
  "fixed bottom-4 z-150 w-12 h-12 flex items-center justify-center p-0 rounded-full bg-white/5 backdrop-blur-md backdrop-saturate-150 border border-white/10 shadow-lg shadow-black/30 text-fg text-xl hover:bg-white/10 hover:border-primary/60 hover:text-primary hover:translate-y-0 active:scale-95 transition focus-visible:outline-2 focus-visible:outline-primary";

// Floating prev/next controls + page indicator, shown below the lg breakpoint
// in place of the tab bar.
export default function MobileTabNav({
  activeTab,
  onTabChange,
}: MobileTabNavProps) {
  const prev = adjacentTab(activeTab, -1);
  const next = adjacentTab(activeTab, 1);
  const label = (id: string) => TABS.find((t) => t.id === id)?.label ?? id;

  return (
    <nav className="lg:hidden" aria-label="Main navigation">
      <button
        type="button"
        className={`${ARROW_BTN} left-4`}
        onClick={() => onTabChange(prev)}
        aria-label={`Previous: ${label(prev)}`}
      >
        ‹
      </button>

      <div className="fixed bottom-4 left-1/2 -translate-x-1/2 z-150 min-h-12 px-5 pt-2 pb-2.5 flex flex-col items-center justify-center gap-1.5 rounded-full bg-white/5 backdrop-blur-md backdrop-saturate-150 border border-white/10 shadow-lg shadow-black/30">
        <span className="text-xs font-medium text-primary" aria-live="polite">
          {label(activeTab)}
        </span>
        <div className="flex gap-0.5">
          {TABS.map((t) => (
            <button
              key={t.id}
              type="button"
              onClick={() => onTabChange(t.id)}
              aria-label={t.label}
              aria-current={t.id === activeTab ? "page" : undefined}
              className="p-1 border-0 bg-transparent rounded-full hover:bg-transparent hover:translate-y-0"
            >
              <span
                className={`block h-1.5 rounded-full transition-all ${
                  t.id === activeTab ? "w-4 bg-primary" : "w-1.5 bg-muted/50"
                }`}
              />
            </button>
          ))}
        </div>
      </div>

      <button
        type="button"
        className={`${ARROW_BTN} right-4`}
        onClick={() => onTabChange(next)}
        aria-label={`Next: ${label(next)}`}
      >
        ›
      </button>
    </nav>
  );
}
