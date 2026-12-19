import { useCallback, useEffect, useState } from "react";
import StatusMessage from "./StatusMessage";
import { shareUrl } from "../../lib/share";

// Mirrors config.ShareLink in config/types.go.
interface ShareLink {
  name: string;
  token: string;
  created: string;
}

// Settings panel for read-only share links (issue #125): create a link,
// copy it, revoke it. Anyone with a link sees Overview, Services and
// Analytics live, but can't change config or trigger a refresh.
export default function ShareLinks() {
  const [links, setLinks] = useState<ShareLink[]>([]);
  const [name, setName] = useState("");
  const [status, setStatus] = useState<{ message: string; isError: boolean }>();
  const [copied, setCopied] = useState<string | null>(null);

  const load = useCallback(async () => {
    try {
      const res = await fetch("/api/config/share");
      if (!res.ok) throw new Error(await res.text());
      setLinks(await res.json());
    } catch (err) {
      setStatus({ message: `Could not load share links: ${(err as Error).message}`, isError: true });
    }
  }, []);

  useEffect(() => {
    const id = setTimeout(load, 0);
    return () => clearTimeout(id);
  }, [load]);

  const create = async () => {
    try {
      const res = await fetch("/api/config/share", {
        method: "POST",
        body: JSON.stringify({ name }),
      });
      if (!res.ok) throw new Error(await res.text());
      setName("");
      setStatus({ message: "Share link created", isError: false });
      await load();
    } catch (err) {
      setStatus({ message: `Could not create link: ${(err as Error).message}`, isError: true });
    }
  };

  const revoke = async (link: ShareLink) => {
    if (!window.confirm(`Revoke "${link.name}"? Anyone using it loses access right away.`)) return;
    try {
      const res = await fetch(`/api/config/share?token=${encodeURIComponent(link.token)}`, {
        method: "DELETE",
      });
      if (!res.ok) throw new Error(await res.text());
      setStatus({ message: `Revoked "${link.name}"`, isError: false });
      await load();
    } catch (err) {
      setStatus({ message: `Could not revoke link: ${(err as Error).message}`, isError: true });
    }
  };

  const copy = async (link: ShareLink) => {
    try {
      await navigator.clipboard.writeText(shareUrl(link.token));
      setCopied(link.token);
      setTimeout(() => setCopied((c) => (c === link.token ? null : c)), 2000);
    } catch {
      window.prompt("Copy this link", shareUrl(link.token));
    }
  };

  return (
    <div className="flex flex-col gap-4 text-left">
      <p className="m-0 text-sm text-muted">
        Anyone with a link can see Overview, Services and Analytics live. They
        can't change settings or trigger a refresh, and API response bodies
        are hidden. Revoke a link to cut off everyone using it.
      </p>

      <div className="flex flex-col sm:flex-row gap-2">
        <input
          type="text"
          value={name}
          onChange={(e) => setName(e.target.value)}
          placeholder="Label, e.g. Family or Status page"
          className="flex-1 px-3 py-2 rounded-lg border border-border bg-elevated text-fg"
          onKeyDown={(e) => e.key === "Enter" && void create()}
        />
        <button type="button" onClick={() => void create()}>
          Create link
        </button>
      </div>

      <StatusMessage message={status?.message} isError={status?.isError} />

      {links.length === 0 ? (
        <p className="m-0 text-sm text-muted">No share links yet.</p>
      ) : (
        <ul className="list-none m-0 p-0 flex flex-col gap-2">
          {links.map((link) => (
            <li
              key={link.token}
              className="flex flex-col md:flex-row md:items-center gap-2 p-3 rounded-xl bg-elevated border border-border"
            >
              <div className="flex-1 min-w-0">
                <p className="m-0 font-semibold text-fg">{link.name}</p>
                <p className="m-0 text-xs text-muted truncate font-mono">
                  {shareUrl(link.token)}
                </p>
                {link.created && (
                  <p className="m-0 text-xs text-muted">
                    Created {new Date(link.created).toLocaleString()}
                  </p>
                )}
              </div>
              <div className="flex gap-2">
                <button type="button" className="text-sm px-3 py-1.5" onClick={() => void copy(link)}>
                  {copied === link.token ? "Copied" : "Copy"}
                </button>
                <a
                  href={shareUrl(link.token)}
                  target="_blank"
                  rel="noreferrer"
                  className="text-sm px-3 py-1.5 rounded-lg border border-border text-fg no-underline hover:text-primary"
                >
                  Open
                </a>
                <button
                  type="button"
                  className="text-sm px-3 py-1.5 text-error"
                  onClick={() => void revoke(link)}
                >
                  Revoke
                </button>
              </div>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
