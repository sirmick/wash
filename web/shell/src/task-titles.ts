import { parseInstanceId } from './clients.ts';

const contextualApps = new Set(['com.wash.ai', 'com.wash.fm', 'com.wash.term', 'com.wash.edit']);

// Presentation only. The router's title remains the caption and the
// authority for application identity and attention.
export interface Task {
  origin: string;
  instanceID: string;
  title: string;
  appID: string;
  windowID: number;
  isRoot?: boolean;
}
export interface TitleState {
  settings?: { original_titles?: boolean };
  titles?: Record<string, string>;
}

export function fileLabel(state: unknown): string {
  const s = state as { path?: unknown; active?: unknown } | undefined;
  const path = s?.active ?? s?.path;
  if (typeof path !== 'string') return '';
  return (
    path
      .split('/')
      .filter(Boolean)
      .at(-1)
      ?.replace(/[\p{Cc}\p{Cf}]/gu, '')
      .trim() ?? ''
  );
}

export function taskTitles(wins: Task[], states: ReadonlyMap<string, TitleState>, file: (id: string) => string) {
  const counts = new Map<string, number>();
  const names = wins.map((w) => {
    if (w.isRoot) return w.title;
    const state = states.get(w.origin);
    const id = parseInstanceId(w.instanceID).bare;
    const manual = state?.titles?.[id];
    if (!manual && (!contextualApps.has(w.appID) || state?.settings?.original_titles)) return w.title;
    const path = w.appID === 'com.wash.edit' || w.appID === 'com.wash.fm' ? file(w.instanceID) : '';
    const name = manual || (path ? (w.appID === 'com.wash.fm' ? 'Files' : 'Editor') + ' · ' + path : w.title);
    const value = w.origin === 'local' ? name : name + ' @' + w.origin;
    counts.set(value, (counts.get(value) ?? 0) + 1);
    return value;
  });
  return names.map((n, i) =>
    wins[i].isRoot || !contextualApps.has(wins[i].appID) || states.get(wins[i].origin)?.settings?.original_titles
      ? n
      : (counts.get(n) ?? 0) > 1
        ? n + ' · ' + wins[i].windowID
        : n,
  );
}
