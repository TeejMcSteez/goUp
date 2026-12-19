import Island from "../layout/Island";
import Update from "../Update";
import ConfigEditor from "../ConfigEditor";
import DisplaySettings from "../DisplaySettings";
import ShareLinks from "../config/ShareLinks";

export default function SettingsView() {
  return (
    <div className="w-full max-w-full overflow-x-hidden">
      <Island title="Server Refresh Schedule">
        <Update />
      </Island>
      <Island title="Configuration">
        <ConfigEditor />
      </Island>
      <Island title="Public Share Links">
        <ShareLinks />
      </Island>
      <Island title="Display">
        <DisplaySettings />
      </Island>
    </div>
  );
}
