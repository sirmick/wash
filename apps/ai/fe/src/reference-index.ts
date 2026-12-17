import { isWebURL, linkTokens, looksLikePath, parseInline, type agentproto, type PathHit } from '@wash/ui';

export interface Mention {
  seq: number;
  token: string;
  label?: string;
  explicit?: boolean;
  image?: boolean;
}

export const isToolActivity = (e: agentproto.Event) => ['tool', 'terminal', 'decision'].includes(e.kind);

// Match AgentSession's ToolRow fallback for adapters with no path field.
export function toolPath(e: agentproto.Event) {
  const title = e.title?.trim() ?? '';
  return e.path || (e.kind === 'tool' && looksLikePath(title) ? title : '');
}

export const sections = ['Files & folders', 'Assets', 'URLs', 'Unavailable'] as const;
export interface Reference {
  path: string;
  section: typeof sections[number];
  mentions: (Mention & { hit?: PathHit })[];
}

const asset = /\.(?:png|jpe?g|gif|webp|svg|ico|bmp|avif|pdf|zip|gz|xz|tar|7z|rar|mp3|mp4|wav|ogg|webm|flac|mov|mkv|iq|cf32|sigmf-data|bin|docx|xlsx|pptx)$/i;

// Snapshot merges and streaming deltas preserve unchanged event objects.
// Cache their extraction independently so a replacement drops stale tokens.
export function referenceScanner() {
  const cache = new WeakMap<agentproto.Event, Mention[]>();
  return (e: agentproto.Event) => {
    const cached = cache.get(e);
    if (cached) return cached;
    const found: Mention[] = [];
    cache.set(e, found);
    const seq = e.seq;
    if (e.kind === 'image') {
      found.push({ seq, token: `Image #${seq} (${e.mime ?? 'image/png'})`, image: true });
      return found;
    }
    const path = toolPath(e);
    if (path) found.push({ seq, token: path, explicit: true });
    if (e.tool_kind === 'attach') return found;
    const toolOutput = isToolActivity(e);
    const text = [path === e.title?.trim() ? undefined : e.title, e.text, e.detail, e.diff, e.reason].filter(Boolean).join('\n');
    for (const line of text.split('\n')) {
      const spans = toolOutput ? [{ t: 'text' as const, s: line }] : parseInline(line);
      for (const span of spans) {
        if (span.t === 'link') {
          const token = span.href.trim();
          const scheme = /^[a-z][\w+.-]*:(?!\d)/i.test(token);
          if (token && !token.startsWith('#') && (!scheme || isWebURL(token) || /^(?:file:\/\/|sandbox:\/(?!\/))/i.test(token))) {
            found.push({ seq, token, label: span.s, explicit: true });
          }
        } else {
          for (const { token } of linkTokens(span.s, { code: span.t === 'code' })) {
            const explicit = /^(?:\.{0,2}\/|~\/)|\/[^/]+\.\w+$/.test(token)
              || asset.test(token) || /\.(?:md|markdown|mdx)(?:#.*)?$/i.test(token)
              || (span.t === 'code' && token.includes('.'));
            found.push({ seq, token, explicit });
          }
        }
      }
    }
    return found;
  };
}

export function groupReferences(mentions: Mention[], hits: Map<string, PathHit>) {
  const groups = new Map<string, Reference>();
  for (const m of mentions) {
    const hit = hits.get(m.token);
    const url = isWebURL(m.token);
    if (!hit && !url && !m.image && !m.explicit) continue;
    const path = hit?.path ?? m.token;
    const section = url ? 'URLs' : m.image ? 'Assets' : !hit ? 'Unavailable'
      : !hit.dir && asset.test(path) ? 'Assets' : 'Files & folders';
    let group = groups.get(path);
    if (!group) {
      group = { path, section, mentions: [] };
      groups.set(path, group);
    }
    group.mentions.push({ ...m, hit });
  }
  return groups;
}
