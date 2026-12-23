// A small, safe Markdown renderer for agent output (docs/AGENT_APP.md §9).
//
// Agents answer in Markdown, so a transcript that renders it as
// pre-wrapped text shows `###` and backticks as literal noise.
//
// The renderer never turns agent text into HTML. Visual engines run in
// isolated frames and receive source through a message channel. Every node is built
// with Solid or the KaTeX DOM API, so agent output — which is model-generated text
// wash does not control — has no path to executing anything, and there is
// no sanitiser to get subtly wrong. That is worth more than completeness:
// this is a deliberately partial Markdown, covering what models actually
// emit in a chat reply.
//
// Supported: ATX headings, fenced code blocks, blockquotes, unordered and
// ordered lists, paragraphs, TeX math, and inline code / bold / italic / links.
// Everything unrecognised renders as its own literal text, which is the
// correct failure for a renderer whose input is untrusted.
//
// Fenced blocks are syntax-highlighted (syntax.ts, which returns text runs
// with roles rather than markup — the no-innerHTML rule survives it) and
// carry a copy button, because taking the command or the patch out of a
// reply is the commonest thing anyone does with one. Their URLs and the
// files they name are links, as in prose (path-links.tsx).

import { Button } from './button';
import { Copy, FileDown } from 'lucide-solid';
import { Visual, formats } from './visual';
import { saveDownload } from './save-download';
import { createMemo, For, Show, createSignal, onCleanup, onMount } from 'solid-js';
import type { Component, JSX } from 'solid-js';
import { tokens } from './tokens';
import { washCopyText } from './clipboard';
import { highlightSpans, syntaxLang } from './syntax';
import type { SyntaxRole } from './syntax';
import { LinkText, LinkedCode, PathLink, WebLink, isWebURL, trimURL, useHits, usePathLinks } from './path-links';

type Block =
  | { t: 'math'; source: string }
  | { t: 'p'; lines: string[] }
  | { t: 'h'; level: number; text: string }
  | { t: 'code'; lang: string; lines: string[]; closed: boolean }
  | { t: 'quote'; lines: string[] }
  | { t: 'list'; ordered: boolean; start: number; items: string[] }
  | { t: 'table'; head: string[]; rows: string[][]; align: Align[] };

/** Column alignment, from the separator row's colons. */
export type Align = 'left' | 'center' | 'right';

const H_RE = /^(#{1,6})\s+(.*)$/;
const FENCE_OPEN_RE = /^\s*(`{3,}|~{3,})(.*)$/;
const UL_RE = /^\s*[-*+]\s+(.*)$/;
const OL_RE = /^\s*\d+[.)]\s+(.*)$/;
const QUOTE_RE = /^\s*>\s?(.*)$/;
// A table row is any line with a pipe in it; what MAKES it a table is the
// separator underneath, so detection always needs two lines.
const TABLE_SEP_RE = /^\s*\|?\s*:?-{2,}:?\s*(\|\s*:?-{2,}:?\s*)*\|?\s*$/;

// splitRow cuts a pipe row into cells, tolerating the optional leading and
// trailing pipes GFM allows.
function splitRow(line: string): string[] {
  let s = line.trim();
  if (s.startsWith('|')) s = s.slice(1);
  if (s.endsWith('|')) s = s.slice(0, -1);
  return s.split('|').map((c) => c.trim());
}

function alignOf(sep: string): Align[] {
  return splitRow(sep).map((c) => {
    const l = c.startsWith(':');
    const r = c.endsWith(':');
    if (l && r) return 'center';
    if (r) return 'right';
    return 'left';
  });
}

function fenceOpen(line: string): { marker: string; lang: string } | null {
  const m = FENCE_OPEN_RE.exec(line);
  if (!m) return null;
  const info = (m[2] ?? '').trim();
  // Backtick info strings cannot themselves contain backticks. Treat that
  // as literal text rather than guessing where the fence should end.
  if (m[1][0] === '`' && info.includes('`')) return null;
  return { marker: m[1], lang: info.split(/\s+/, 1)[0] ?? '' };
}

function fenceClose(line: string, open: { marker: string }): boolean {
  const s = line.trim();
  const ch = open.marker[0];
  if (!s.startsWith(ch.repeat(open.marker.length))) return false;
  for (let i = 0; i < s.length; i++) {
    if (s[i] !== ch) return false;
  }
  return true;
}

/** parseBlocks splits text into block-level chunks. */
export function parseBlocks(src: string): Block[] {
  const lines = src.split('\n');
  const out: Block[] = [];
  let i = 0;

  const flushPara = (buf: string[]) => {
    if (buf.length) out.push({ t: 'p', lines: buf.slice() });
    buf.length = 0;
  };

  const para: string[] = [];
  while (i < lines.length) {
    const line = lines[i];

    const fence = fenceOpen(line);
    if (fence) {
      flushPara(para);
      const body: string[] = [];
      i++;
      // An unterminated fence runs to the end — which is exactly what a
      // half-streamed code block looks like, and it must still render.
      while (i < lines.length && !fenceClose(lines[i], fence)) body.push(lines[i++]);
      const closed = i < lines.length;
      if (closed) i++;
      out.push({ t: 'code', lang: fence.lang, lines: body, closed });
      continue;
    }

    // Keep multiline TeX opaque to lists, tables and emphasis. A missing
    // closer during streaming must never swallow a following code fence.
    const open = line.trim();
    if (open === '\\[' || open === '$$') {
      const close = open === '$$' ? '$$' : '\\]';
      let end = i + 1;
      while (end < lines.length && lines[end].trim() !== close &&
             lines[end].trim() !== open && !fenceOpen(lines[end])) end++;
      if (lines[end]?.trim() === close) {
        flushPara(para);
        out.push({ t: 'math', source: lines.slice(i, end + 1).join('\n').trim() });
        i = end + 1;
        continue;
      }
    }

    const h = H_RE.exec(line);
    if (h) {
      flushPara(para);
      out.push({ t: 'h', level: h[1].length, text: h[2] });
      i++;
      continue;
    }

    if (QUOTE_RE.test(line)) {
      flushPara(para);
      const body: string[] = [];
      while (i < lines.length) {
        const m = QUOTE_RE.exec(lines[i]);
        if (!m) break;
        body.push(m[1]);
        i++;
      }
      out.push({ t: 'quote', lines: body });
      continue;
    }

    // A table: this line has pipes and the NEXT one is a separator.
    if (line.includes('|') && i + 1 < lines.length && TABLE_SEP_RE.test(lines[i + 1])) {
      flushPara(para);
      const head = splitRow(line);
      const align = alignOf(lines[i + 1]);
      i += 2;
      const rows: string[][] = [];
      while (i < lines.length && lines[i].includes('|') && lines[i].trim() !== '') {
        rows.push(splitRow(lines[i]));
        i++;
      }
      out.push({ t: 'table', head, rows, align });
      continue;
    }

    const isUL = UL_RE.test(line);
    const isOL = OL_RE.test(line);
    if (isUL || isOL) {
      flushPara(para);
      const items: string[] = [];
      const start = isOL ? Number(line.trim().match(/^\d+/)![0]) : 1;
      const re = isUL ? UL_RE : OL_RE;
      while (i < lines.length) {
        const m = re.exec(lines[i]);
        if (!m) {
          // Blank lines between items make a loose list, not a new list.
          let next = i;
          while (next < lines.length && lines[next].trim() === '') next++;
          if (next > i && next < lines.length && re.test(lines[next])) { i = next; continue; }
          break;
        }
        items.push(m[1]);
        i++;
      }
      out.push({ t: 'list', ordered: isOL, start, items });
      continue;
    }

    if (line.trim() === '') {
      flushPara(para);
      i++;
      continue;
    }

    para.push(line);
    i++;
  }
  flushPara(para);
  return out;
}

type Span =
  | { t: 'math'; s: string }
  | { t: 'text'; s: string }
  | { t: 'code'; s: string }
  | { t: 'strong'; s: string }
  | { t: 'em'; s: string }
  | { t: 'link'; s: string; href: string }
  | { t: 'url'; s: string };

// Inline scanner. Code spans win over emphasis, because `*` inside
// backticks is a literal asterisk and getting that backwards mangles
// every shell glob an agent prints. A bare URL is a token of its own, so
// the `_` and `*` inside one are never emphasis. A link's target may hold
// one level of brackets: Wikipedia's /wiki/Glider_(video_game) is a whole
// address, not one cut at its first `)`.
// An `_` inside a word is not emphasis (CommonMark agrees): fat_cfm.py and
// merge_gate.sh are names, and italicising between them split the path.
// Leave single dollars alone: prices and shell variables are common here.
const INLINE_RE = /(?<!\\)(?:\\\(.+?\\\)|\\\[.+?\\\]|\$\$.+?\$\$)|(`[^`]+`)|(\[[^\]]*\]\((?:[^()\n]|\([^()\n]*\))+\))|(https?:\/\/[^\s<>"'`]+)|(\*\*[^*]+\*\*)|(\*[^*]+\*)|((?<!\w)_[^_]+_(?!\w))/;

export function parseInline(src: string): Span[] {
  const out: Span[] = [];
  let rest = src;
  for (;;) {
    const m = INLINE_RE.exec(rest);
    if (!m || m.index === undefined) break;
    // Consume the Markdown image marker only for local sandbox links.
    const image = rest[m.index - 1] === '!' && /^\[[^\]]*\]\(sandbox:\//i.test(m[0]);
    const end = image ? m.index - 1 : m.index;
    if (end > 0) out.push({ t: 'text', s: rest.slice(0, end) });
    let tok = m[0];
    if (tok.startsWith('`')) {
      out.push({ t: 'code', s: tok.slice(1, -1) });
    } else if (tok.startsWith('\\') || tok.startsWith('$$')) {
      out.push({ t: 'math', s: tok });
    } else if (tok.startsWith('[')) {
      const close = tok.indexOf(']');
      out.push({ t: 'link', s: tok.slice(1, close), href: tok.slice(close + 2, -1) });
    } else if (tok.startsWith('http')) {
      tok = trimURL(tok);
      out.push({ t: 'url', s: tok });
    } else if (tok.startsWith('**')) {
      out.push({ t: 'strong', s: tok.slice(2, -2) });
    } else {
      out.push({ t: 'em', s: tok.slice(1, -1) });
    }
    rest = rest.slice(m.index + tok.length);
  }
  if (rest) out.push({ t: 'text', s: rest });
  return out;
}

// Role → colour for highlighted code. The accent tokens, not a bespoke
// syntax palette: a fence in a transcript is a few lines of context, not
// an editor, and re-skinning with the pack matters more here than
// matching wash-edit's CodeMirror theme hue for hue.
export const ROLE_COLOR: Record<SyntaxRole, string> = {
  keyword: tokens.accentMagenta,
  string: tokens.accentGreen,
  comment: tokens.fgDim,
  number: tokens.accentOrange,
  type: tokens.accentCyan,
  function: tokens.accentBlue,
  property: tokens.accentTeal,
  operator: tokens.fgMuted,
  meta: tokens.accentViolet,
  add: tokens.accentGreen,
  del: tokens.accentRed,
  hunk: tokens.accentCyan,
};

/** Colours a run of code by its role. Exported because the transcript
 *  renders agentd's unified diffs with the same span list. */
export const HighlightedCode: Component<{ code: string; lang?: string }> = (p) => (
  <For each={highlightSpans(p.code, syntaxLang(p.lang ?? ''))}>
    {(s) => (
      <Show when={s.role} fallback={<>{s.text}</>}>
        <span style={{ color: ROLE_COLOR[s.role!] }}>{s.text}</span>
      </Show>
    )}
  </For>
);

const preStyle: JSX.CSSProperties = {
  margin: 0,
  background: tokens.bgInset,
  border: `1px solid ${tokens.borderMenu}`,
  'border-radius': tokens.radiusMd,
  padding: `${tokens.spaceMd}px`,
  font: tokens.type.monoSm,
  color: tokens.fg,
  'overflow-x': 'auto',
};

/** One fenced block: highlighted, with a copy button.
 *
 *  The button is the answer to the commonest thing anyone does with agent
 *  output — take the command or the patch and use it. Selecting a <pre>
 *  by hand picks up the surrounding prose as often as not, and "copy the
 *  whole reply" (the menubar's verb) is the wrong grain for one block. */
export const CodeBlock: Component<{ code: string; lang?: string }> = (p) => {
  const [copied, setCopied] = createSignal(false);
  let timer: ReturnType<typeof setTimeout> | undefined;
  onCleanup(() => clearTimeout(timer));
  const copy = () => {
    washCopyText(p.code);
    setCopied(true);
    clearTimeout(timer);
    // Long enough to read, short enough that the button is ready again
    // before anyone reaches for it a second time.
    timer = setTimeout(() => setCopied(false), 1200);
  };
  return (
    <div style={{ position: 'relative' }}>
      <button
        type="button"
        data-testid="markdown-copy"
        data-wash-hit
        title="Copy this block"
        onClick={copy}
        style={{
          position: 'absolute',
          top: `${tokens.spaceXs}px`,
          right: `${tokens.spaceXs}px`,
          font: tokens.type.monoSm,
          padding: `1px ${tokens.spaceSm}px`,
          'border-radius': tokens.radiusSm,
          border: `1px solid ${tokens.borderMenu}`,
          background: tokens.bgMenu,
          color: copied() ? tokens.accentGreen : tokens.fgMuted,
          cursor: 'pointer',
          opacity: '0.85',
        }}
      >
        {copied() ? 'Copied' : 'Copy'}
      </button>
      {/* Its own scroll container: a long command must not make the
          whole transcript scroll sideways. */}
      <pre style={preStyle}>
        <LinkedCode code={p.code} lang={p.lang} color={(r) => ROLE_COLOR[r]} />
      </pre>
    </div>
  );
};

const codeStyle: JSX.CSSProperties = {
  font: tokens.type.monoSm,
  background: tokens.bgInset,
  border: `1px solid ${tokens.borderMenu}`,
  'border-radius': tokens.radiusSm,
  padding: '1px 4px',
};

// Only backend-confirmed sandbox images can trigger a read. Keep the
// ordinary link available while loading and when decoding fails.
const ArtifactImage: Component<{ token: string; path: string; label: string }> = (p) => {
  const files = usePathLinks()?.files;
  const [src, setSrc] = createSignal('');
  onMount(() => {
    if (!files || /\.(svg|tiff?)$/i.test(p.path)) return;
    const dim = /\.(png|jpe?g|gif)$/i.test(p.path) ? 960 : 0;
    void files.url(p.token, { dim }).then(setSrc).catch(() => {});
  });
  return (
    <Show when={src()} fallback={p.label || p.path}>
      <img src={src()} alt={p.label || p.path} onError={() => setSrc('')}
        style={{ display: 'block', 'max-width': '100%', 'max-height': '60vh', 'object-fit': 'contain' }} />
    </Show>
  );
};

// A Markdown link. A web target is an anchor; a file the host vouches for
// (path-links.tsx) opens that file; anything else — a relative path the
// host cannot resolve, an unknown scheme — is text plus its target, so
// nothing is lost and nothing runs.
const LinkSpan: Component<{ label: string; href: string }> = (p) => {
  const linked = !!usePathLinks();
  const hits = useHits(() => (linked && !isWebURL(p.href) ? [{ token: p.href.trim(), start: 0, end: p.href.length }] : []));
  const hit = () => hits().get(p.href.trim());
  return (
    <Show
      when={hit()}
      fallback={
        <Show
          when={isWebURL(p.href)}
          fallback={
            <>
              <span style={{ color: tokens.accentBlue }}>{p.label}</span>
              <span style={{ color: tokens.fgDim, font: tokens.type.monoSm }}>
                {' '}
                ({p.href})
              </span>
            </>
          }
        >
          <WebLink href={p.href.trim()}>{p.label}</WebLink>
        </Show>
      }
    >
      <PathLink hit={hit()!}>
        <Show when={hit()!.artifact === 'image'} fallback={p.label || p.href}>
          <ArtifactImage token={hit()!.token} path={hit()!.path} label={p.label} />
        </Show>
      </PathLink>
    </Show>
  );
};

// Native MathML needs no global stylesheet or bundled fonts. Each token
// has its own Solid owner, including when streaming replaces a message.
const Equation: Component<{ source: string }> = (p) => {
  const display = !p.source.startsWith('\\(');
  const tex = p.source.slice(2, -2).trim();
  let host!: HTMLSpanElement;
  let disposed = false;
  onCleanup(() => { disposed = true; });
  onMount(async () => {
    if (!tex || tex.length > 8192) return;
    try {
      const { default: katex } = await import('katex');
      if (disposed) return;
      katex.render(tex, host, {
        output: 'mathml', displayMode: display,
        // Returning false would replace the entire expression with a red command name.
        trust: () => { throw new Error('Untrusted TeX command'); },
        throwOnError: true, maxExpand: 500, maxSize: 20,
      });
    } catch {
      // Unsupported TeX or an unavailable chunk. render clears its target.
      host.textContent = p.source;
    }
  });
  return (
    <span ref={host} style={display ? {
      display: 'block', 'overflow-x': 'auto', 'white-space': 'pre-wrap', padding: '0.3em 0',
    } : undefined}>{p.source}</span>
  );
};

// Every span's text goes through LinkText, so a URL or a file named in
// prose, in bold or in backticks is a link — the file when the host can
// open it.
const Inline: Component<{ text: string }> = (p) => (
  <For each={parseInline(p.text)}>
    {(s) => (
      <Show when={s.t !== 'text'} fallback={<LinkText text={s.s} />}>
        <Show when={s.t === 'math'}>
          <Equation source={s.s} />
        </Show>
        <Show when={s.t === 'code'}>
          <code style={codeStyle}><LinkText text={s.s} code /></code>
        </Show>
        <Show when={s.t === 'strong'}>
          <strong style={{ 'font-weight': '600' }}><LinkText text={s.s} /></strong>
        </Show>
        <Show when={s.t === 'em'}>
          <em><LinkText text={s.s} /></em>
        </Show>
        <Show when={s.t === 'link'}>
          <LinkSpan label={s.s} href={(s as { href: string }).href} />
        </Show>
        <Show when={s.t === 'url'}>
          <WebLink href={s.s} />
        </Show>
      </Show>
    )}
  </For>
);

export interface MarkdownProps {
  text: string;
}

/** Renders Markdown as Solid elements. Never touches innerHTML. */
export const Markdown: Component<MarkdownProps> = (props) => {
  // Keep completed frames and their zoom/source state while later prose streams.
  const blocks = createMemo<Block[]>((prev = []) => parseBlocks(props.text).map((b, i) => {
    const old = prev[i];
    return b.t === 'code' && b.closed && old?.t === 'code' && old.closed &&
      b.lang === old.lang && b.lines.join('\n') === old.lines.join('\n') ? old : b;
  }));
  return <div style={{ display: 'flex', 'flex-direction': 'column', gap: `${tokens.spaceMd}px` }}>
    <For each={blocks()}>
      {(b) => (
        <>
          {b.t === 'math' && <Equation source={b.source} />}
          <Show when={b.t === 'p'}>
            <div style={{ 'white-space': 'pre-wrap', 'overflow-wrap': 'anywhere' }}>
              <Inline text={(b as { lines: string[] }).lines.join('\n')} />
            </div>
          </Show>

          <Show when={b.t === 'h'}>
            <div
              style={{
                font: (b as { level: number }).level <= 2 ? tokens.type.titleSm : tokens.type.textMd,
                'font-weight': '600',
                color: tokens.fg,
                'margin-top': `${tokens.spaceXs}px`,
              }}
            >
              <Inline text={(b as { text: string }).text} />
            </div>
          </Show>

          {b.t === 'code' && (() => {
            const code = b.lines.join('\n');
            const lang = b.lang.toLowerCase();
            const block = () => <CodeBlock code={code} lang={b.lang} />;
            return b.closed && formats.includes(lang)
              ? <Visual code={code} lang={lang}>{block()}</Visual> : block();
          })()}

          <Show when={b.t === 'quote'}>
            <div
              style={{
                'border-left': `2px solid ${tokens.borderMenu}`,
                'padding-left': `${tokens.spaceMd}px`,
                color: tokens.fgMuted,
                'white-space': 'pre-wrap',
              }}
            >
              <Inline text={(b as { lines: string[] }).lines.join('\n')} />
            </div>
          </Show>

          <Show when={b.t === 'table'}>
            {b.t === 'table' && <div style={{display:'flex', gap:'6px'}}>
              <Button variant="icon" size="sm" title="Copy table" aria-label="Copy table" onClick={() => washCopyText(
                [b.head,...b.rows].map(row => row.join('\t')).join('\n'))}><Copy size={15}/></Button>
              <Button variant="icon" size="sm" title="Download CSV" aria-label="Download CSV" onClick={() => {
                const csv = [b.head,...b.rows].map(row => row.map(cell => {
                  const safe = /^[=+@-]/.test(cell) && !Number.isFinite(Number(cell)) ? "'" + cell : cell;
                  return '"' + safe.replaceAll('"','""') + '"';
                }).join(',')).join('\r\n');
                saveDownload('table.csv', [new TextEncoder().encode(csv)], 'table-download');
              }}><FileDown size={15}/></Button>
            </div>}
            {/* Its own scroll container. A wide table must not make the
                whole transcript scroll sideways — the same rule the code
                blocks follow. */}
            <div style={{ 'overflow-x': 'auto', 'max-width': '100%' }}>
              <table
                style={{
                  'border-collapse': 'collapse',
                  font: tokens.type.textSm,
                  // Digits in a column only read as a column when they
                  // line up.
                  'font-variant-numeric': 'tabular-nums',
                }}
              >
                <thead>
                  <tr>
                    <For each={(b as { head: string[] }).head}>
                      {(h, ci) => (
                        <th
                          style={{
                            'text-align': (b as { align: Align[] }).align[ci()] ?? 'left',
                            padding: `${tokens.spaceXs}px ${tokens.spaceMd}px`,
                            'border-bottom': `1px solid ${tokens.borderMenu}`,
                            color: tokens.fg,
                            'font-weight': '600',
                            'white-space': 'nowrap',
                          }}
                        >
                          <Inline text={h} />
                        </th>
                      )}
                    </For>
                  </tr>
                </thead>
                <tbody>
                  <For each={(b as { rows: string[][] }).rows}>
                    {(row) => (
                      <tr>
                        <For each={row}>
                          {(cell, ci) => (
                            <td
                              style={{
                                'text-align': (b as { align: Align[] }).align[ci()] ?? 'left',
                                padding: `${tokens.spaceXs}px ${tokens.spaceMd}px`,
                                'border-bottom': `1px solid ${tokens.borderMenu}`,
                                'vertical-align': 'top',
                              }}
                            >
                              <Inline text={cell} />
                            </td>
                          )}
                        </For>
                      </tr>
                    )}
                  </For>
                </tbody>
              </table>
            </div>
          </Show>

          <Show when={b.t === 'list'}>
            <div style={{ display: 'flex', 'flex-direction': 'column', gap: `${tokens.spaceXs}px` }}>
              <For each={(b as { items: string[] }).items}>
                {(item, idx) => (
                  <div style={{ display: 'flex', gap: `${tokens.spaceMd}px` }}>
                    <span style={{ color: tokens.fgDim, flex: 'none', 'min-width': '1.2em' }}>
                      {(b as { ordered: boolean }).ordered ? `${idx() + (b as { start: number }).start}.` : '•'}
                    </span>
                    <span style={{ 'overflow-wrap': 'anywhere' }}>
                      <Inline text={item} />
                    </span>
                  </div>
                )}
              </For>
            </div>
          </Show>
        </>
      )}
    </For>
  </div>;
};

// The link helpers live with the path links; these were always here.
export { LinkText, isWebURL, trimURL };
