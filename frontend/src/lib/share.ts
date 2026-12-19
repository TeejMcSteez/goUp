// Read-only share links (issue #125). The server serves this same SPA at
// /share/<token>/; when the page is opened that way, the app runs in a
// read-only mode: no Settings tab, no manual refresh, and the websocket goes
// through the token-checked /share/<token>/ws.
const match = window.location.pathname.match(/^\/share\/([A-Za-z0-9_-]+)/);

export const SHARE_TOKEN: string | null = match ? match[1] : null;
export const IS_SHARED_VIEW = SHARE_TOKEN !== null;

// Path prefix for this view's websocket: "" for the normal dashboard.
export const SHARE_PREFIX = SHARE_TOKEN ? `/share/${SHARE_TOKEN}` : "";

// Full URL a share link is opened at.
export function shareUrl(token: string): string {
  return `${window.location.origin}/share/${token}/`;
}
