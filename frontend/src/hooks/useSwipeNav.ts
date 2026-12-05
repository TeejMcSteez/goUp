import { useEffect, useRef } from "react";

const MIN_DISTANCE = 60; // px of horizontal travel
const MAX_DURATION = 600; // ms — longer is a drag/scroll, not a swipe
const DIRECTION_RATIO = 1.5; // |dx| must exceed |dy| by this factor

// Elements where a horizontal drag means something else (text selection,
// sliders, chart cursors). Add data-no-swipe to opt any element out.
const IGNORE_SELECTOR =
  "input, textarea, select, canvas, [contenteditable], .uplot, [data-no-swipe]";

function isInHorizontalScroller(el: Element | null): boolean {
  while (el && el !== document.body) {
    if (el.scrollWidth > el.clientWidth) {
      const ox = getComputedStyle(el).overflowX;
      if (ox === "auto" || ox === "scroll") return true;
    }
    el = el.parentElement;
  }
  return false;
}

/**
 * Calls onPrev/onNext on a horizontal swipe, only while `query` matches
 * (defaults to below Tailwind's lg breakpoint).
 */
export function useSwipeNav(
  onPrev: () => void,
  onNext: () => void,
  query = "(max-width: 1023.98px)",
) {
  const handlers = useRef({ onPrev, onNext });
  useEffect(() => {
    handlers.current = { onPrev, onNext };
  });

  useEffect(() => {
    const mql = window.matchMedia(query);
    let start: { x: number; y: number; t: number } | null = null;

    const onStart = (e: TouchEvent) => {
      start = null;
      if (!mql.matches || e.touches.length !== 1) return;
      const target = e.target as Element | null;
      if (target?.closest(IGNORE_SELECTOR) || isInHorizontalScroller(target))
        return;
      const t = e.touches[0];
      start = { x: t.clientX, y: t.clientY, t: Date.now() };
    };

    const onEnd = (e: TouchEvent) => {
      if (!start) return;
      const t = e.changedTouches[0];
      const dx = t.clientX - start.x;
      const dy = t.clientY - start.y;
      const dt = Date.now() - start.t;
      start = null;
      if (
        dt > MAX_DURATION ||
        Math.abs(dx) < MIN_DISTANCE ||
        Math.abs(dx) < Math.abs(dy) * DIRECTION_RATIO
      )
        return;
      // Skip if the user was selecting text.
      if (window.getSelection()?.toString()) return;
      if (dx > 0) handlers.current.onPrev();
      else handlers.current.onNext();
    };

    const onCancel = () => {
      start = null;
    };

    window.addEventListener("touchstart", onStart, { passive: true });
    window.addEventListener("touchend", onEnd, { passive: true });
    window.addEventListener("touchcancel", onCancel, { passive: true });
    return () => {
      window.removeEventListener("touchstart", onStart);
      window.removeEventListener("touchend", onEnd);
      window.removeEventListener("touchcancel", onCancel);
    };
  }, [query]);
}
