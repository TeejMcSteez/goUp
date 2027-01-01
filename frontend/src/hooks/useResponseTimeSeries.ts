import type { AlignedData } from "uplot";
import { useQueryClient } from "@tanstack/react-query";
import useLiveQuery from "./useLiveQuery";
import { liveConnection } from "../queryClient";

export interface ResponseTimeSeries {
  names: string[];
  seq: number;
  // [unixSeconds, service1Ms, service2Ms, ...] with nulls where a service
  // has no sample at a given time
  data: AlignedData;
  // true while a stream is still filling it in (or broke off)
  partial?: boolean;
}

// Mirrors server/protocol.go encodeFrame. All integers little-endian.
//
//   0  u8   frame type (0 = snapshot, 1 = append)
//   1  u8   padding
//   2  u16  column count
//   4  u32  seq
//   8  u32  row count
//  12  name table: per column [u8 len][utf8 bytes],
//      padded to a 4 byte boundary
//      ts:   rows x u32 unix seconds (ascending)
//      cols: columns x rows x u32 response time in microseconds, 0 = no sample
const FRAME_SNAPSHOT = 0;
const FRAME_APPEND = 1;
const HEADER_SIZE = 12;
const US_PER_MS = 1_000;

const MAX_U32 = 0xffffffff;
// The first frame is drawn at once, later ones at most this often: each redraw
// copies the whole series.
const PUBLISH_INTERVAL_MS = 150;
// Rows are stored slightly out of time order, so a resumed stream re-reads a
// little of what it already has.
const RESUME_OVERLAP_SECS = 300;

const align4 = (n: number) => (n + 3) & ~3;

const LITTLE_ENDIAN = new Uint8Array(new Uint32Array([1]).buffer)[0] === 1;

// Zero-copy view on little-endian hosts (every browser in practice), with a
// DataView fallback so a big-endian host still decodes correctly.
function u32View(buf: ArrayBuffer, offset: number, length: number) {
  if (LITTLE_ENDIAN) return new Uint32Array(buf, offset, length);
  const dv = new DataView(buf, offset, length * 4);
  const out = new Uint32Array(length);
  for (let i = 0; i < length; i++) out[i] = dv.getUint32(i * 4, true);
  return out;
}

export function decodeFrame(buf: ArrayBuffer) {
  if (buf.byteLength < HEADER_SIZE)
    throw new Error("Response time frame too short");

  const dv = new DataView(buf);
  const typ = dv.getUint8(0);
  const colCount = dv.getUint16(2, true);
  const seq = dv.getUint32(4, true);
  const rows = dv.getUint32(8, true);

  if (typ !== FRAME_SNAPSHOT && typ !== FRAME_APPEND)
    throw new Error(`Unknown response time frame type ${typ}`);

  const names: string[] = [];
  let o = HEADER_SIZE;
  const bytes = new Uint8Array(buf);
  const decoder = new TextDecoder();
  for (let c = 0; c < colCount; c++) {
    const len = bytes[o++];
    names.push(decoder.decode(bytes.subarray(o, o + len)));
    o += len;
  }
  o = align4(o);

  if (o + rows * 4 * (1 + colCount) > buf.byteLength)
    throw new Error("Response time frame truncated");

  const ts = u32View(buf, o, rows);
  o += rows * 4;

  const cols: (number | null)[][] = [];
  for (let c = 0; c < colCount; c++) {
    const raw = u32View(buf, o, rows);
    o += rows * 4;
    const ms: Array<number | null> = Array.from({ length: rows });
    for (let i = 0; i < rows; i++) {
      const v = raw[i];
      ms[i] = v === 0 ? null : v / US_PER_MS;
    }
    cols.push(ms);
  }

  return { typ, seq, names, ts, cols };
}

type Frame = ReturnType<typeof decodeFrame>;
type SeriesColumns = [ArrayLike<number>, ...(number | null)[][]];

export type ResponseTimeRange =
  | ""
  | "1hr"
  | "12hr"
  | "day"
  | "week"
  | "month"
  | "year";

const HOUR = 60 * 60;
const DAY = 24 * HOUR;

// Window length in seconds; "" (all time) has no window.
const RANGE_SECONDS: Record<ResponseTimeRange, number | null> = {
  "": null,
  "1hr": HOUR,
  "12hr": 12 * HOUR,
  day: DAY,
  week: 7 * DAY,
  month: 30 * DAY,
  year: 365 * DAY,
};

// Nested under "responseTime" so websocket pushes invalidate it too.
const queryKey = (range: ResponseTimeRange) =>
  ["responseTime", "series", range] as const;

// Collects streamed frames into one series. Rows are merged by timestamp and
// columns by name, because neighbouring frames can overlap and each only lists
// the services it has samples for.
function createSeriesBuilder(seed: ResponseTimeSeries | null) {
  const ts: number[] = [];
  const cols = new Map<string, (number | null)[]>();
  let names: string[] = [];
  let seq = 0;

  if (seed) {
    const [seedTs, ...seedCols] = seed.data as unknown as SeriesColumns;
    for (let i = 0; i < seedTs.length; i++) ts.push(seedTs[i]);
    names = seed.names;
    names.forEach((name, c) => cols.set(name, seedCols[c].slice()));
  }

  function column(name: string) {
    let col = cols.get(name);
    if (!col) {
      col = Array.from({ length: ts.length }, () => null);
      cols.set(name, col);
      // Sorted like the server's snapshots, so colours match. Otherwise the
      // array is reused, which keeps chart options stable.
      names = [...cols.keys()].sort();
    }
    return col;
  }

  // Index of the row for t, inserting an empty one if there is none
  function rowFor(t: number) {
    let row = ts.length;
    while (row > 0 && ts[row - 1] >= t) row--;
    if (ts[row] === t) return row;
    if (row === ts.length) {
      ts.push(t);
      for (const col of cols.values()) col.push(null);
    } else {
      ts.splice(row, 0, t);
      for (const col of cols.values()) col.splice(row, 0, null);
    }
    return row;
  }

  return {
    add(frame: Frame) {
      seq = frame.seq;
      const targets = frame.names.map(column);
      for (let i = 0; i < frame.ts.length; i++) {
        const row = rowFor(frame.ts[i]);
        frame.cols.forEach((col, c) => {
          if (col[i] != null) targets[c][row] = col[i];
        });
      }
    },
    // A copy, so later frames don't change what's already in the cache
    build(partial: boolean): ResponseTimeSeries | null {
      if (ts.length === 0) return null;
      return {
        names,
        seq,
        partial,
        data: [
          Uint32Array.from(ts),
          ...names.map((name) => cols.get(name)!.slice()),
        ] as AlignedData,
      };
    },
  };
}

// Streams the full history (or the trailing window), calling onProgress with
// what has arrived so far. Given a partial series from a stream that broke
// off, it picks up where that one stopped.
async function fetchStream(
  range: ResponseTimeRange,
  partial: ResponseTimeSeries | null,
  signal: AbortSignal,
  onProgress: (series: ResponseTimeSeries) => void,
): Promise<ResponseTimeSeries | null> {
  const windowSecs = RANGE_SECONDS[range];
  let from =
    windowSecs == null ? 1 : Math.floor(Date.now() / 1000) - windowSecs;
  if (partial) {
    const ts = partial.data[0];
    from = Math.max(from, ts[ts.length - 1] - RESUME_OVERLAP_SECS);
  }

  const builder = createSeriesBuilder(partial);
  let lastPublish = -Infinity;
  await liveConnection.requestStream(
    // No upper bound, so browser clock skew can't hide fresh rows
    { type: "plotRt", plotRt: { from, to: MAX_U32 } },
    (buf) => {
      builder.add(decodeFrame(buf));
      const now = performance.now();
      if (now - lastPublish < PUBLISH_INTERVAL_MS) return;
      lastPublish = now;
      const series = builder.build(true);
      if (series) onProgress(series);
    },
    signal,
  );
  return builder.build(false);
}

// Maps each frame column to its column index in prev by name, since a window
// only holds the services that reported in it. Returns null when the frame
// can't be lined up (e.g. a new service), so the caller falls back to a fresh
// stream.
function mapColumns(prev: ResponseTimeSeries, frame: Frame): number[] | null {
  const index = new Map(prev.names.map((name, i) => [name, i]));
  const map = frame.names.map((name) => index.get(name) ?? -1);
  return map.includes(-1) ? null : map;
}

// Appends the frame's rows onto prev without mutating it. The window starts
// at prev's last timestamp (inclusive), so a row at that same second merges
// into prev's last row instead of duplicating it.
function mergeFrame(
  prev: ResponseTimeSeries,
  frame: Frame,
  colMap: number[],
): ResponseTimeSeries {
  const [prevTs, ...prevCols] = prev.data as unknown as SeriesColumns;
  const prevLen = prevTs.length;
  const lastTs = prevTs[prevLen - 1];

  let start = 0;
  while (start < frame.ts.length && frame.ts[start] <= lastTs) start++;
  const added = frame.ts.length - start;

  const ts = new Uint32Array(prevLen + added);
  ts.set(prevTs);
  ts.set(frame.ts.subarray(start), prevLen);

  const pad: null[] = Array.from({ length: added }, () => null);
  const cols = prevCols.map((col) => col.concat(pad));

  frame.cols.forEach((col, c) => {
    const target = cols[colMap[c]];
    for (let i = 0; i < col.length; i++) {
      const v = col[i];
      if (v == null || frame.ts[i] < lastTs) continue;
      target[i < start ? prevLen - 1 : prevLen + i - start] = v;
    }
  });

  return {
    // Same reference keeps chart options (built from names) stable.
    names: prev.names,
    seq: frame.seq,
    data: [ts, ...cols] as AlignedData,
  };
}

// Drops leading rows older than cutoff so a windowed series keeps sliding
// instead of growing with every append. Names (and so columns) are kept,
// even if a service no longer has samples in the window.
function trimBefore(
  series: ResponseTimeSeries,
  cutoff: number,
): ResponseTimeSeries {
  const [ts, ...cols] = series.data as unknown as SeriesColumns;
  let start = 0;
  while (start < ts.length && ts[start] < cutoff) start++;
  if (start === 0) return series;

  return {
    names: series.names,
    seq: series.seq,
    data: [
      Uint32Array.from(ts).subarray(start),
      ...cols.map((col) => col.slice(start)),
    ] as AlignedData,
  };
}

// Only rows recorded since prev's newest timestamp.
async function fetchAppend(
  prev: ResponseTimeSeries,
  range: ResponseTimeRange,
  refetchAll: () => Promise<ResponseTimeSeries | null>,
): Promise<ResponseTimeSeries | null> {
  const prevTs = prev.data[0];
  const lastTs = prevTs[prevTs.length - 1];

  // Unix seconds, same unit as the frame; the server fills `to` with its
  // own clock so browser clock skew can't hide fresh rows. The reply is a
  // snapshot-typed frame of just that window, merged in like an append.
  const buf = await liveConnection.request<ArrayBuffer>({
    type: "rt",
    rtParams: { type: 1, from: String(lastTs) },
  });
  const frame = decodeFrame(buf);
  if (frame.ts.length === 0) return prev;

  const colMap = mapColumns(prev, frame);
  if (!colMap) return refetchAll();
  const merged = mergeFrame(prev, frame, colMap);

  const windowSecs = RANGE_SECONDS[range];
  if (windowSecs == null) return merged;
  // Cut relative to the newest (server-stamped) row, not the browser clock
  const mergedTs = merged.data[0];
  return trimBefore(merged, mergedTs[mergedTs.length - 1] - windowSecs);
}

export default function useResponseTimeSeries(range: ResponseTimeRange = "") {
  const queryClient = useQueryClient();
  const key = queryKey(range);

  // First fetch (or after the cache was dropped) streams the series into the
  // cache as it arrives; every refetch after that only pulls the rows newer
  // than what's cached.
  const fetchSeries = (ctx: { signal: AbortSignal }) => {
    const prev = queryClient.getQueryData<ResponseTimeSeries | null>(key);
    const stream = (partial: ResponseTimeSeries | null) =>
      // ctx.signal is only read here: reading it makes react-query abort the
      // fetch on unmount, which a short append doesn't need
      fetchStream(range, partial, ctx.signal, (series) =>
        queryClient.setQueryData(key, series),
      );
    if (!prev || prev.partial) return stream(prev ?? null);
    return fetchAppend(prev, range, () => stream(null));
  };

  return useLiveQuery(key, fetchSeries, { structuralSharing: false });
}
