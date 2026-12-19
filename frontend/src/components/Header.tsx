import QuickServices from "./QuickServices";
import { IS_SHARED_VIEW } from "../lib/share";

export default function Header() {
  return (
    <header className="sticky top-0 z-200 bg-app-bg border-b border-border">
      {IS_SHARED_VIEW && (
        <div className="flex items-center justify-center gap-2 px-4 py-1.5 text-xs text-muted bg-elevated border-b border-border">
          <span className="w-1.5 h-1.5 rounded-full bg-primary" />
          Read-only shared view
        </div>
      )}
      <QuickServices />
    </header>
  );
}
