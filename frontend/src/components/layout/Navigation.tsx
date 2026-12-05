import { TABS } from "./viewRegistry";

interface NavigationProps {
  activeTab: string;
  onTabChange: (tab: string) => void;
}

export default function Navigation({
  activeTab,
  onTabChange,
}: NavigationProps) {
  return (
    <nav
      className="hidden lg:block sticky top-0 z-100 bg-app-bg border-b border-border px-4"
      role="tablist"
      aria-label="Main navigation"
    >
      <div className="flex gap-1 max-w-350 mx-auto overflow-x-auto">
        {TABS.map((tab) => (
          <button
            key={tab.id}
            role="tab"
            aria-selected={activeTab === tab.id}
            aria-controls={`${tab.id}-panel`}
            id={`${tab.id}-tab`}
            className={`relative px-6 py-4 bg-transparent border-none text-sm font-medium cursor-pointer whitespace-nowrap transition-colors duration-200 hover:text-fg focus-visible:outline focus-visible:outline-primary focus-visible:-outline-offset-2 ${
              activeTab === tab.id ? "text-primary tab-active" : "text-muted"
            }`}
            onClick={() => onTabChange(tab.id)}
            tabIndex={activeTab === tab.id ? 0 : -1}
          >
            {tab.label}
          </button>
        ))}
      </div>
    </nav>
  );
}
