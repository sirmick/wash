// Shared xterm.js wrapper. Owns: xterm + FitAddon construction,
// raw-channel I/O wiring, pre-mount byte buffer, ResizeObserver
// refit, live font (family/size) application, and a right-click
// copy/paste context menu. Consumers own: tab/pane orchestration,
// focus policy, keyboard shortcuts (passed in), backend messaging,
// the font choice (driven in via the fontId/fontSize props — the
// picker now lives in the consumer's menubar, not this menu), and
// the OSC window title (surfaced via onTitle).
//
// xterm and its addons (fit, search, web-links, unicode11) are externalized to the shared
// vendor bundle (web/shell/build-vendor.mjs); consumers' vite configs
// already list every name in `rollupOptions.external`.

import { Terminal as XTerm } from '@xterm/xterm';
import { FitAddon } from '@xterm/addon-fit';
import { SearchAddon } from '@xterm/addon-search';
import type { ISearchOptions } from '@xterm/addon-search';
import { WebLinksAddon } from '@xterm/addon-web-links';
import { TERM_URL_RE } from './term-url.ts';
import { Unicode11Addon } from '@xterm/addon-unicode11';
import { ensureScrollbarStyles } from './scrollbars';
import type { ILink, ILinkProvider, ITheme } from '@xterm/xterm';
import { Show, createEffect, createSignal, onCleanup, onMount } from 'solid-js';
import type { Component, JSX } from 'solid-js';

import { washAssetUrl } from './assets';
import { Menu, MenuItem, MenuSeparator, ShortcutHint } from './menu';
import { PASTE_SELECTION_EVENT, resolvePaste, washCopyText, washPasteText, washSelectionText, washSetSelection, type PasteSelectionEvent } from './clipboard';
import { parseOsc52 } from './term-osc52';
import { Osc99, parseOsc777, parseOsc9, type TermNotification } from './term-notify';
import { washAppearance, onAppearanceChange } from './packs';

// Terminal palettes by pack appearance. The component uses these when no
// explicit `theme` prop is given, and flips live when the pack changes.
// Dark is the canonical Solarized Dark; light is a clean WHITE terminal
// (not cream) with an ANSI set tuned to read on white.
export const TERM_THEME_DARK: ITheme = {
  // Dead-black background like an out-of-the-box Linux terminal, with the
  // GNOME-Terminal "Tango" ANSI set — the familiar default, readable on
  // pure black (Solarized's #002b36 base read as washed-out grey and left
  // a visible bar where a #000 container showed through underneath).
  background: '#000000', foreground: '#d0d0d0',
  cursor: '#d0d0d0', cursorAccent: '#000000', selectionBackground: '#3a3a3a',
  black: '#000000', red: '#cc0000', green: '#4e9a06', yellow: '#c4a000',
  blue: '#3465a4', magenta: '#75507b', cyan: '#06989a', white: '#d3d7cf',
  brightBlack: '#555753', brightRed: '#ef2929', brightGreen: '#8ae234', brightYellow: '#fce94f',
  brightBlue: '#729fcf', brightMagenta: '#ad7fa8', brightCyan: '#34e2e2', brightWhite: '#eeeeec',
};
export const TERM_THEME_LIGHT: ITheme = {
  background: '#ffffff', foreground: '#2b2b2b',
  cursor: '#2b2b2b', cursorAccent: '#ffffff', selectionBackground: '#cfe0ff',
  black: '#2b2b2b', red: '#c0341d', green: '#1d7a37', yellow: '#8a6d00',
  blue: '#1c5fd6', magenta: '#9426a8', cyan: '#0a7e8c', white: '#cfcfcf',
  brightBlack: '#6b6b6b', brightRed: '#e0402a', brightGreen: '#2a9a4a', brightYellow: '#a88500',
  brightBlue: '#3a7bff', brightMagenta: '#b944cc', brightCyan: '#1aa0b0', brightWhite: '#000000',
};
const termThemeFor = (a: 'light' | 'dark'): ITheme => (a === 'light' ? TERM_THEME_LIGHT : TERM_THEME_DARK);

// Extra named palettes for the Theme menu. These are the canonical
// upstream color sets (16 ANSI + bg/fg/cursor/selection); the menu pins
// one, or "Follow desktop" leaves the Dark/Light pair above tracking the
// pack. appearance tags the palette light/dark so consumers can group or
// pick a sensible cursorAccent — purely metadata.
export const TERM_THEME_SOLARIZED_DARK: ITheme = {
  background: '#002b36', foreground: '#839496',
  cursor: '#93a1a1', cursorAccent: '#002b36', selectionBackground: '#073642',
  black: '#073642', red: '#dc322f', green: '#859900', yellow: '#b58900',
  blue: '#268bd2', magenta: '#d33682', cyan: '#2aa198', white: '#eee8d5',
  brightBlack: '#586e75', brightRed: '#cb4b16', brightGreen: '#586e75', brightYellow: '#657b83',
  brightBlue: '#839496', brightMagenta: '#6c71c4', brightCyan: '#93a1a1', brightWhite: '#fdf6e3',
};
export const TERM_THEME_SOLARIZED_LIGHT: ITheme = {
  background: '#fdf6e3', foreground: '#657b83',
  cursor: '#586e75', cursorAccent: '#fdf6e3', selectionBackground: '#eee8d5',
  black: '#073642', red: '#dc322f', green: '#859900', yellow: '#b58900',
  blue: '#268bd2', magenta: '#d33682', cyan: '#2aa198', white: '#eee8d5',
  brightBlack: '#002b36', brightRed: '#cb4b16', brightGreen: '#586e75', brightYellow: '#657b83',
  brightBlue: '#839496', brightMagenta: '#6c71c4', brightCyan: '#93a1a1', brightWhite: '#fdf6e3',
};
export const TERM_THEME_DRACULA: ITheme = {
  background: '#282a36', foreground: '#f8f8f2',
  cursor: '#f8f8f2', cursorAccent: '#282a36', selectionBackground: '#44475a',
  black: '#21222c', red: '#ff5555', green: '#50fa7b', yellow: '#f1fa8c',
  blue: '#bd93f9', magenta: '#ff79c6', cyan: '#8be9fd', white: '#f8f8f2',
  brightBlack: '#6272a4', brightRed: '#ff6e6e', brightGreen: '#69ff94', brightYellow: '#ffffa5',
  brightBlue: '#d6acff', brightMagenta: '#ff92df', brightCyan: '#a4ffff', brightWhite: '#ffffff',
};
export const TERM_THEME_GRUVBOX_DARK: ITheme = {
  background: '#282828', foreground: '#ebdbb2',
  cursor: '#ebdbb2', cursorAccent: '#282828', selectionBackground: '#504945',
  black: '#282828', red: '#cc241d', green: '#98971a', yellow: '#d79921',
  blue: '#458588', magenta: '#b16286', cyan: '#689d6a', white: '#a89984',
  brightBlack: '#928374', brightRed: '#fb4934', brightGreen: '#b8bb26', brightYellow: '#fabd2f',
  brightBlue: '#83a598', brightMagenta: '#d3869b', brightCyan: '#8ec07c', brightWhite: '#ebdbb2',
};
export const TERM_THEME_NORD: ITheme = {
  background: '#2e3440', foreground: '#d8dee9',
  cursor: '#d8dee9', cursorAccent: '#2e3440', selectionBackground: '#434c5e',
  black: '#3b4252', red: '#bf616a', green: '#a3be8c', yellow: '#ebcb8b',
  blue: '#81a1c1', magenta: '#b48ead', cyan: '#88c0d0', white: '#e5e9f0',
  brightBlack: '#4c566a', brightRed: '#bf616a', brightGreen: '#a3be8c', brightYellow: '#ebcb8b',
  brightBlue: '#81a1c1', brightMagenta: '#b48ead', brightCyan: '#8fbcbb', brightWhite: '#eceff4',
};

export interface TermTheme {
  id: string;
  label: string;
  appearance: 'dark' | 'light';
  theme: ITheme;
}

// The Theme menu's pinnable palettes. The 'dark'/'light' ids match the
// canonical Dark/Light pair (and the menu testids the e2e suite drives),
// so they must stay stable.
export const TERM_THEMES: TermTheme[] = [
  { id: 'dark', label: 'Dark (Tango)', appearance: 'dark', theme: TERM_THEME_DARK },
  { id: 'solarized-dark', label: 'Solarized Dark', appearance: 'dark', theme: TERM_THEME_SOLARIZED_DARK },
  { id: 'dracula', label: 'Dracula', appearance: 'dark', theme: TERM_THEME_DRACULA },
  { id: 'gruvbox-dark', label: 'Gruvbox Dark', appearance: 'dark', theme: TERM_THEME_GRUVBOX_DARK },
  { id: 'nord', label: 'Nord', appearance: 'dark', theme: TERM_THEME_NORD },
  { id: 'light', label: 'Light', appearance: 'light', theme: TERM_THEME_LIGHT },
  { id: 'solarized-light', label: 'Solarized Light', appearance: 'light', theme: TERM_THEME_SOLARIZED_LIGHT },
];

export function themeById(id: string | undefined): TermTheme | undefined {
  return id ? TERM_THEMES.find((t) => t.id === id) : undefined;
}

// Double-click word selection: treat a "word" as an identifier run
// ([A-Za-z0-9_]) and break on every other symbol, so double-clicking
// `bin` in /usr/local/bin selects just that segment. xterm's default
// only breaks on whitespace and a few brackets, so it would grab the
// whole path. This is the full ASCII punctuation set MINUS '_' (kept a
// word char so snake_case identifiers stay one word).
const TERM_WORD_SEPARATORS = ' !"#$%&\'()*+,-./:;<=>?@[\\]^`{|}~';

// isMac gates the copy keybinding: on macOS Ctrl+C must always stay
// SIGINT and Cmd (meta)+C copies; on every other platform Ctrl+C copies
// when there's a selection and otherwise falls through as SIGINT.
const isMac =
  typeof navigator !== 'undefined' &&
  /Mac|iPhone|iPad|iPod/.test(
    (navigator as unknown as { userAgentData?: { platform?: string } }).userAgentData?.platform ||
      navigator.platform ||
      '',
  );

// Concrete monospace fallback shown while a bundled woff2 loads. MUST be a
// real font stack, never a CSS var() — xterm measures cell width on a
// canvas, which can't resolve var(), so a var() string yields the wrong
// cell width (wide letter-spacing) on first load.
const TERM_FALLBACK_STACK = 'ui-monospace, Menlo, Consolas, "DejaVu Sans Mono", monospace';

// ---- font registry ----

export interface TermFont {
  id: string;
  label: string;
  // CSS font stack handed to xterm. For bundled fonts the first
  // family is the FontFace we register; the rest are fallbacks shown
  // until the woff2 finishes loading.
  stack: string;
  // family name + woff2 URLs (relative, run through washAssetUrl) for
  // bundled fonts. Omitted for the system stack — nothing to load.
  family?: string;
  url?: string;
  boldUrl?: string;
}

// The curated picker list. System Mono needs no download; the other
// two are bundled woff2 under web/shell/public/fonts (served at
// /fonts/*). xterm's canvas renderer ignores ligatures, so these are
// chosen for their glyph shapes, not Fira/JetBrains ligature sets.
export const TERM_FONTS: TermFont[] = [
  { id: 'system', label: 'System Mono', stack: TERM_FALLBACK_STACK },
  {
    id: 'jetbrains-mono',
    label: 'JetBrains Mono',
    stack: '"JetBrains Mono", ui-monospace, Menlo, Consolas, monospace',
    family: 'JetBrains Mono',
    url: 'fonts/JetBrainsMono-Regular.woff2',
    boldUrl: 'fonts/JetBrainsMono-Bold.woff2',
  },
  {
    id: 'fira-code',
    label: 'Fira Code',
    stack: '"Fira Code", ui-monospace, Menlo, Consolas, monospace',
    family: 'Fira Code',
    url: 'fonts/FiraCode-Regular.woff2',
    boldUrl: 'fonts/FiraCode-Bold.woff2',
  },
  // Bundled woff2 (web/shell/public/fonts), loaded on demand like the two
  // above — latin subsets (~12-18KB Reg+Bold). xterm.js draws box-drawing/
  // block glyphs itself, so the fonts don't need them. Licenses ship in
  // web/shell/public/fonts (per-font LICENSE + TerminalFonts-LICENSES.txt).
  {
    id: 'source-code-pro',
    label: 'Source Code Pro',
    stack: '"Source Code Pro", ui-monospace, Menlo, Consolas, monospace',
    family: 'Source Code Pro',
    url: 'fonts/SourceCodePro-Regular.woff2',
    boldUrl: 'fonts/SourceCodePro-Bold.woff2',
  },
  {
    id: 'ibm-plex-mono',
    label: 'IBM Plex Mono',
    stack: '"IBM Plex Mono", ui-monospace, Menlo, Consolas, monospace',
    family: 'IBM Plex Mono',
    url: 'fonts/IBMPlexMono-Regular.woff2',
    boldUrl: 'fonts/IBMPlexMono-Bold.woff2',
  },
  {
    id: 'inconsolata',
    label: 'Inconsolata',
    stack: '"Inconsolata", ui-monospace, Menlo, Consolas, monospace',
    family: 'Inconsolata',
    url: 'fonts/Inconsolata-Regular.woff2',
    boldUrl: 'fonts/Inconsolata-Bold.woff2',
  },
  {
    id: 'roboto-mono',
    label: 'Roboto Mono',
    stack: '"Roboto Mono", ui-monospace, Menlo, Consolas, monospace',
    family: 'Roboto Mono',
    url: 'fonts/RobotoMono-Regular.woff2',
    boldUrl: 'fonts/RobotoMono-Bold.woff2',
  },
  {
    id: 'cascadia-code',
    label: 'Cascadia Code',
    stack: '"Cascadia Code", "Cascadia Mono", ui-monospace, monospace',
    family: 'Cascadia Code',
    url: 'fonts/Cascadia-Regular.woff2',
    boldUrl: 'fonts/Cascadia-Bold.woff2',
  },
  {
    id: 'ubuntu-mono',
    label: 'Ubuntu Mono',
    stack: '"Ubuntu Mono", ui-monospace, monospace',
    family: 'Ubuntu Mono',
    url: 'fonts/UbuntuMono-Regular.woff2',
    boldUrl: 'fonts/UbuntuMono-Bold.woff2',
  },
  {
    id: 'dejavu-mono',
    label: 'DejaVu Sans Mono',
    stack: '"DejaVu Sans Mono", ui-monospace, monospace',
    family: 'DejaVu Sans Mono',
    url: 'fonts/DejaVuMono-Regular.woff2',
    boldUrl: 'fonts/DejaVuMono-Bold.woff2',
  },
  // Menlo/Consolas are system fonts (Apple/Microsoft) — not bundleable; they
  // render where installed and otherwise fall back to monospace.
  { id: 'menlo', label: 'Menlo / Consolas', stack: 'Menlo, Consolas, "Liberation Mono", monospace' },
];

// TERM_SCROLLBACK_LINES is how much output a terminal keeps client-side.
// Paired with the router's ChannelScrollbackMaxBytes: keeping less here
// would silently discard a reattach replay, keeping much more costs
// browser memory per tab for history nobody scrolls back to.
export const TERM_SCROLLBACK_LINES = 20_000;

// TERM_INSET_PX is the breathing room on each side of the character grid.
// Applied to the .xterm element (see term.open below) because that is what
// FitAddon's column arithmetic accounts for.
const TERM_INSET_PX = 10;

export const TERM_DEFAULT_FONT_ID = 'system';
export const TERM_DEFAULT_FONT_SIZE = 12;
export const TERM_MIN_FONT_SIZE = 9;
export const TERM_MAX_FONT_SIZE = 20;

export function fontById(id: string | undefined): TermFont {
  return TERM_FONTS.find((f) => f.id === id) ?? TERM_FONTS[0];
}

const clampSize = (px: number) =>
  Math.max(TERM_MIN_FONT_SIZE, Math.min(TERM_MAX_FONT_SIZE, Math.round(px)));

// Module-level so every terminal shares one load per font. The id is
// added optimistically before awaiting to dedupe concurrent loads;
// removed on failure so a later selection can retry.
const loadedFonts = new Set<string>();
async function ensureFontLoaded(f: TermFont): Promise<void> {
  if (!f.url || !f.family || loadedFonts.has(f.id)) return;
  if (typeof document === 'undefined' || !('fonts' in document)) return;
  loadedFonts.add(f.id);
  try {
    const faces = [new FontFace(f.family, `url(${washAssetUrl(f.url)})`, { weight: '400' })];
    if (f.boldUrl) {
      faces.push(new FontFace(f.family, `url(${washAssetUrl(f.boldUrl)})`, { weight: '700' }));
    }
    await Promise.all(faces.map((face) => face.load().then((ld) => document.fonts.add(ld))));
  } catch {
    loadedFonts.delete(f.id);
  }
}

// The slice of xterm 5.5's private RenderService the reveal repaint uses
// (see remeasureGlyphs). Every member optional: absent means a no-op.
interface RenderServiceInternals {
  _renderer?: { value?: { handleCharSizeChanged?: () => void } };
  _renderRows?: (start: number, end: number) => void;
}

// TermModes is the terminal-mode state a reattaching consumer
// persists and re-seeds. The scrollback replay only carries the
// byte TAIL of a session, so mode-setting sequences emitted once at
// app start (alt-screen 1049, bracketed paste 2004, mouse 1000/1002/
// 1006, application cursor keys 1, cursor visibility 25, …) can fall
// outside the window — reattaching into a long-running vim/htop then
// renders into the wrong buffer with dead mouse/paste handling.
//
// Tracked from the byte stream via xterm's own parser hooks (no
// bespoke VT parsing) and reported through onModesChanged; fed back
// on remount via initialModes, which is written into the fresh xterm
// BEFORE the replay so alt-screen content paints into the right
// buffer. SGR/charset state is deliberately NOT tracked — apps
// re-emit it with every drawing batch, so it is always in-window.
export interface TermModes {
  // DECSET/DECRST private modes by number: true = set (h), false =
  // explicitly reset (l). Untouched modes are absent (default state).
  // JSON round-trips turn the keys into strings; consumers treat the
  // index type as cosmetic.
  dec: Record<number, boolean>;
  // ESC = (application keypad, true) / ESC > (normal, false).
  keypad?: boolean;
}

// modesToSeq synthesizes the escape sequence that restores m on a
// fresh terminal. Numeric order keeps the output deterministic.
function modesToSeq(m: TermModes): string {
  let s = '';
  const ns = Object.keys(m.dec)
    .map(Number)
    .filter((n) => Number.isFinite(n) && n > 0)
    .sort((a, b) => a - b);
  for (const n of ns) s += `\x1b[?${n}${m.dec[n] ? 'h' : 'l'}`;
  if (m.keypad !== undefined) s += m.keypad ? '\x1b=' : '\x1b>';
  return s;
}

// parseOsc7 turns an OSC 7 payload into a path. The payload is a
// `file://` URL whose host is the machine name (empty or "localhost" in
// the common case); a non-file scheme yields null. The host is not
// checked here — a shell reached over ssh reports ITS paths, and the
// consumer's backend already refuses a directory that does not exist
// locally, which is the check that matters. Percent-escapes are decoded
// (a space is `%20` on the wire).
export function parseOsc7(data: string): string | null {
  const m = /^file:\/\/[^/]*(\/.*)$/.exec(data.trim());
  if (!m) return null;
  try {
    return decodeURIComponent(m[1]);
  } catch {
    return m[1];
  }
}

// Bound on distinct tracked mode numbers — a guardrail against a
// hostile/buggy stream growing the persisted blob without limit.
const MAX_TRACKED_MODES = 64;

export interface TerminalAPI {
  focus: () => void;
  fit: () => void;
  write: (data: string | Uint8Array) => void;
  cols: () => number;
  rows: () => number;
  xterm: () => XTerm | null;
  modes: () => TermModes;
  // Imperative edit actions, so window chrome (e.g. the term app's
  // menubar) can drive copy/paste/selection without re-deriving the
  // clipboard wiring. copySelection mirrors the selection to the wash +
  // system clipboards and returns whether there was anything to copy.
  copySelection: () => boolean;
  paste: () => void;
  // pasteText types text into the pty as if it had been pasted (bracketed
  // paste and all), bypassing the clipboard. For text the CONSUMER
  // composed — dropped file paths, a snippet — where a smart-paste
  // dialog about "structure" would be about the consumer's own quoting.
  pasteText: (text: string) => void;
  selectAll: () => void;
  clearScreen: () => void;
  hasSelection: () => boolean;
  // proposeGrid answers "what grid would a host of w×h px get" with THIS
  // terminal's cell metrics — the same arithmetic FitAddon runs on the
  // live host. A consumer that is about to open a pty for a pane that
  // does not exist yet (wash-term's split / new tab) uses it to ask for
  // the right size up front instead of 80×24-then-resize, so the first
  // prompt is drawn at the width the pane will have. Null before mount.
  proposeGrid: (w: number, h: number) => { cols: number; rows: number } | null;
  // Find in scrollback (@xterm/addon-search). findNext/findPrevious scroll
  // the viewport to the match and decorate every hit; they return whether
  // anything matched. clearSearch drops the decorations (closing the find
  // bar). onSearchResults reports the live "n of m" whenever it changes;
  // resultCount is -1 when the addon stopped counting (past its highlight
  // limit). Returns an unsubscribe.
  findNext: (query: string, opts?: TermSearchOptions) => boolean;
  findPrevious: (query: string, opts?: TermSearchOptions) => boolean;
  clearSearch: () => void;
  onSearchResults: (cb: (r: { resultIndex: number; resultCount: number }) => void) => () => void;
}

// TermSearchOptions is the consumer-facing slice of the addon's options:
// the three toggles a find bar exposes. Decoration colours are the
// component's (they follow the theme), not the consumer's.
export interface TermSearchOptions {
  regex?: boolean;
  caseSensitive?: boolean;
  wholeWord?: boolean;
  // incremental: the query grew by a character, so a match that still
  // starts at the current selection stays put instead of jumping ahead.
  incremental?: boolean;
}

// TermLinks turns terminal output into something clickable. It is a pure
// seam: this component finds the candidates and draws the underline, the
// consumer decides what a path IS and what opening one means — a terminal
// component has no business knowing about wash's open routing, and the
// same component runs in edit's agent pane where "open" means something
// else again.
export interface TermLinks {
  // openUrl activates @xterm/addon-web-links: http(s) URLs in output get
  // underlined and clicking one calls this. Omit and no URL handling is
  // installed at all (the addon is not even loaded).
  openUrl?: (uri: string) => void;
  // probePaths is asked, per visible line, which of the path-shaped tokens
  // on it actually exist. It gets the raw tokens as they appear in the
  // output (absolute, ./relative, or ~/…) and returns the subset that is
  // real; the consumer resolves them against whatever it thinks the cwd is
  // and is expected to cache, because this runs on every render of every
  // line the pointer crosses. Omit and no path links are offered.
  probePaths?: (tokens: string[]) => Promise<string[]>;
  // openPath is the click, with the token exactly as probePaths saw it.
  openPath?: (token: string) => void;
}

// PATH_TOKEN matches what could be a path in terminal output: absolute
// (/etc/hosts), explicitly relative (./x, ../x) or home-relative (~/x).
// A bare `foo/bar` is deliberately NOT a candidate — in a terminal most
// such tokens are not paths (git branches, urls' tails, "and/or"), and a
// wrong underline is worse than a missing one. The trailing character
// class excludes what usually terminates a path in prose rather than
// belonging to it; a real file whose name ends in one of those is the
// price.
const PATH_TOKEN = /(?:~|\.{1,2})?\/[^\s'"`<>|()[\]{}]*[^\s'"`<>|()[\]{},.;:!?]/g;

// TermCursorStyle is xterm's cursor shapes, named for a preferences UI.
export type TermCursorStyle = 'block' | 'underline' | 'bar';

// IS_MAC decides macOptionIsMeta. It is a property of the KEYBOARD the
// browser is attached to, not a user preference: on a Mac, Option+key
// produces a composed character (Option+B is ∫), so without this every
// Meta binding in readline, emacs and vim is unreachable from a wash
// terminal. Everywhere else the same flag would break AltGr.
const IS_MAC = typeof navigator !== 'undefined'
  && /Mac|iPhone|iPad|iPod/.test(navigator.platform || navigator.userAgent || '');

export interface TerminalProps {
  // channelId opts the component into the raw-channel I/O path:
  // bytes from openRawChannel(channelId) get written into xterm,
  // and term.onData sends out via writeRaw(channelId). Omit (or
  // pass 0) to manage I/O externally — push output via api.write()
  // from onReady, and receive input via onInput.
  channelId?: number;
  // origin routes the pty raw channel to the owning host's connection
  // (docs/REMOTE.md §4) — pass the app's props.origin so a terminal on a
  // remote host isn't mis-routed to the local router. Defaults to local.
  origin?: string;
  // onInput fires for every keystroke / paste when the caller is
  // managing I/O externally (no channelId). Ignored when channelId
  // is set — the component routes through window.wash.writeRaw in
  // that case.
  onInput?: (bytes: Uint8Array) => void;
  // fontFamily, when set, is used verbatim as the xterm font stack
  // and disables the bundled-font picker / loader (caller owns the
  // font). Leave unset to drive the family from fontId instead.
  fontFamily?: string;
  // fontId selects one of TERM_FONTS (bundled woff2 are loaded on
  // demand). Defaults to TERM_DEFAULT_FONT_ID.
  fontId?: string;
  fontSize?: number;
  theme?: ITheme;
  // appearanceOverride pins the xterm palette to dark or light, ignoring
  // the desktop pack's appearance. Leave unset to follow the pack live
  // (the default). `theme` still wins over this when both are given.
  appearanceOverride?: 'dark' | 'light';
  customKeyHandler?: (ev: KeyboardEvent) => boolean;
  onResize?: (cols: number, rows: number) => void;
  onReady?: (api: TerminalAPI) => void;
  // onTitle fires with the terminal's OSC window title (ESC]0;…/ESC]2;…)
  // whenever the running program sets it — used by the term app to
  // label the tab. Empty string when the program clears the title.
  onTitle?: (title: string) => void;
  // onCwd fires with the shell's working directory whenever it reports
  // one through OSC 7 (`ESC ] 7 ; file://host/path BEL` — zsh, fish, and
  // bash with a PROMPT_COMMAND hook all emit it). A consumer uses it to
  // start the next tab where this one is. Absent for shells that never
  // report; the consumer's backend falls back to /proc.
  onCwd?: (cwd: string) => void;
  // contextMenu enables the right-click Copy/Paste menu (default on).
  contextMenu?: boolean;
  // menuExtras appends host-supplied items to that menu (below a
  // separator) — e.g. wash-term's pane verbs. It is handed a close
  // callback so an item can dismiss the menu after acting. Plain
  // Copy/Paste stays the default; consumers that pass nothing are
  // unaffected.
  menuExtras?: (close: () => void) => JSX.Element;
  // initialCols/initialRows open the fresh xterm at a specific grid
  // instead of fitting to the container — set them to the pty's
  // current size on reattach so the scrollback replay renders at the
  // width it was emitted for. After the replay drains, the component
  // fits to the container and xterm reflows soft-wrapped lines.
  // Read once at mount.
  initialCols?: number;
  initialRows?: number;
  // initialModes re-seeds persisted terminal-mode state (see
  // TermModes) into the fresh xterm before any replay bytes. Read
  // once at mount.
  initialModes?: TermModes;
  // onModesChanged fires whenever the tracked mode state changes;
  // consumers persist it (debounced) for the next remount.
  onModesChanged?: (m: TermModes) => void;
  // beforePaste is the smart-paste hook (docs/AGENT_TERM.md §10). Every
  // paste path in this component funnels through it: the context menu, the
  // Ctrl+Shift+V binding, the imperative api.paste(), and the browser's own
  // paste event on the xterm textarea. Return the text to paste (possibly
  // repaired), or null to cancel. Omit it and pastes go through untouched —
  // this component holds no policy of its own.
  beforePaste?: (text: string, ctx: { bracketedPaste?: boolean }) => Promise<string | null>;
  // onStalled fires when this terminal typed input but got no output back
  // for several seconds under an otherwise-live channel (docs/PTY_ROBUST.md,
  // Fix D). The component already self-heals with a resync nudge; consumers
  // can use this to show a "terminal stalled — recovering…" affordance
  // instead of leaving the user staring at an unexplained black screen.
  onStalled?: () => void;
  // cursorStyle / cursorBlink are the caller's cursor preference, applied
  // live. Defaults: a blinking block, which is what xterm does anyway.
  cursorStyle?: TermCursorStyle;
  cursorBlink?: boolean;
  // scrollback overrides TERM_SCROLLBACK_LINES — the desktop-wide
  // preference. Applied live, so raising it keeps what is already there
  // and lowering it trims from the top.
  scrollback?: number;
  // onBell fires on BEL (\a) from the program. The component draws
  // nothing itself — what a bell should LOOK like is the consumer's
  // (a pane flash, a tab badge, a window attention flag).
  onBell?: () => void;
  // onNotify fires when the program raises a desktop notification (OSC 9,
  // 777 or 99 — see term-notify.ts). Like onBell, showing it is the
  // consumer's; omit and the sequences are swallowed.
  onNotify?: (n: TermNotification) => void;
  // onActivity fires when output arrives, coalesced to at most one call
  // per ACTIVITY_MS. A per-byte callback would be a signal write per
  // frame during a build.
  onActivity?: () => void;
  // links makes output clickable — http(s) URLs and existing file paths.
  // Read once at mount (the callbacks are read live, so a consumer can
  // close over changing state).
  links?: TermLinks;
}

export const Terminal: Component<TerminalProps> = (props) => {
  let hostEl!: HTMLDivElement;

  let term: XTerm | null = null;
  let fit: FitAddon | null = null;
  let search: SearchAddon | null = null;

  // Right-click menu position (null = closed) + cached selection
  // state captured at open time so Copy can grey out with no
  // selection.
  const [menu, setMenu] = createSignal<{ x: number; y: number } | null>(null);
  const [hasSel, setHasSel] = createSignal(false);

  // ---- stall watchdog (docs/PTY_ROBUST.md, Fix D — FE half) ----
  // Every network-layer wedge (credit stall, dead-but-open client, stale
  // ownership) is already fixed router-side (Fix A-C) and recovers via a
  // channel.resync the moment the FE grants credit again. The one gap the
  // design doc leaves open is an FE that never notices it's stuck — a
  // socket that looks "up" (heartbeat fine, other channels/tabs fine)
  // while this one terminal went dark. We only flag "typed something,
  // heard nothing back for STALL_MS" — a plain idle shell (no input, no
  // output) is normal and must never trip this. On trip we log it (was
  // previously silent), notify the consumer so it can show an affordance,
  // and self-heal by nudging the router with a harmless zero-byte credit
  // grant: a no-op on the ledger, but it makes handleChannelCredit
  // re-check `behind` and resync this channel if it was suppressed.
  const STALL_MS = 8000;
  let lastTxAt = 0;
  let awaitingOutput = false;
  let lastNudgeAt = 0;

  // Subscribe synchronously when in raw-channel mode so bytes the
  // router has already buffered (pendingRaw) flush into our local
  // queue before xterm exists; the queue drains into xterm after
  // first fit() so initial output paints into a correctly-sized
  // viewport rather than xterm's 80×24 default. External-I/O mode
  // is the caller's responsibility — they hold the api.write
  // handle and decide when to feed bytes.
  let pending: { bytes: Uint8Array; replay: boolean }[] | null = [];
  // xterm parses asynchronously. Queue both boundaries with the snapshot
  // so they cannot affect live output queued before or after it. Keep
  // stdin enabled throughout for keystrokes and paste.
  let replaying = false;
  const writeOutput = (data: Uint8Array | string, replay: boolean, done?: () => void) => {
    if (!term) return;
    if (!replay) {
      term.write(data, done);
      return;
    }
    term.write('', () => { replaying = true; });
    term.write(data, () => {
      replaying = false;
      done?.();
    });
  };
  // ACTIVITY_MS coalesces onActivity. Long enough that a noisy build is a
  // handful of calls a second, short enough that a single line of output
  // in a background tab lights its dot at once.
  const ACTIVITY_MS = 250;
  let lastActivityAt = 0;
  const writeOrBuffer = (bytes: Uint8Array, replay = false) => {
    awaitingOutput = false;
    if (props.onActivity) {
      const now = Date.now();
      if (now - lastActivityAt >= ACTIVITY_MS) {
        lastActivityAt = now;
        props.onActivity();
      }
    }
    if (pending) pending.push({ bytes, replay });
    else writeOutput(bytes, replay);
  };
  const channelId = props.channelId ?? 0;
  const origin = props.origin ?? 'local';
  const unsub = channelId > 0
    ? window.wash.openRawChannelFor(origin, channelId, writeOrBuffer)
    : () => {};

  const encoder = new TextEncoder();

  const reportResize = () => {
    if (!term || !props.onResize) return;
    props.onResize(term.cols, term.rows);
  };

  // proposeGrid mirrors @xterm/addon-fit's proposeDimensions for a host of
  // the given size: the .xterm element's padding (TERM_INSET_PX) and the
  // viewport scrollbar come off the width, the padding off the height,
  // and the rest is floored into cells. Cell metrics come from the render
  // service, which is where the addon reads them too; before the first
  // render there are none, and the caller falls back to its default.
  const proposeGrid = (w: number, h: number): { cols: number; rows: number } | null => {
    if (!term || !term.element) return null;
    const core = (term as unknown as {
      _core?: {
        _renderService?: { dimensions?: { css?: { cell?: { width: number; height: number } } } };
        viewport?: { scrollBarWidth?: number };
      };
    })._core;
    const cell = core?._renderService?.dimensions?.css?.cell;
    if (!cell || !(cell.width > 0) || !(cell.height > 0)) return null;
    const scrollbar = term.options.scrollback === 0 ? 0 : (core?.viewport?.scrollBarWidth ?? 0);
    const cs = window.getComputedStyle(term.element);
    const padH = (parseInt(cs.paddingLeft) || 0) + (parseInt(cs.paddingRight) || 0);
    const padV = (parseInt(cs.paddingTop) || 0) + (parseInt(cs.paddingBottom) || 0);
    const availW = Math.floor(w) - padH - scrollbar;
    const availH = Math.floor(h) - padV;
    return {
      cols: Math.max(2, Math.floor(availW / cell.width)),
      rows: Math.max(1, Math.floor(availH / cell.height)),
    };
  };

  // searchOptions merges the consumer's toggles with the decoration set.
  // Decorations are what make a find bar usable in a terminal: without
  // them only the active match (the selection) is visible, and the other
  // hits on screen are invisible. Colours are fixed amber/orange — legible
  // on every palette in TERM_THEMES, light or dark — with a border so a
  // match on a same-coloured cell still reads.
  const searchOptions = (o?: TermSearchOptions): ISearchOptions => ({
    regex: !!o?.regex,
    caseSensitive: !!o?.caseSensitive,
    wholeWord: !!o?.wholeWord,
    incremental: !!o?.incremental,
    decorations: {
      matchBackground: '#7a5c00',
      matchBorder: '#c49a00',
      matchOverviewRuler: '#c49a00',
      activeMatchBackground: '#c46a00',
      activeMatchBorder: '#ffb84d',
      activeMatchColorOverviewRuler: '#ffb84d',
    },
  });

  // ---- path links ----
  //
  // lineCells reads one buffer line as a string PLUS a per-character map
  // back to its column, walking cells rather than using translateToString
  // so a CJK or emoji cell earlier on the line doesn't shift every
  // underline that follows it by a column.
  const lineCells = (y: number): { text: string; cols: number[] } | null => {
    const buf = term?.buffer.active;
    const line = buf?.getLine(y - 1);
    if (!buf || !line) return null;
    const cell = buf.getNullCell();
    let text = '';
    const cols: number[] = [];
    for (let x = 0; x < line.length; x++) {
      line.getCell(x, cell);
      if (cell.getWidth() === 0) continue; // right half of a wide cell
      const chars = cell.getChars() || ' ';
      for (let i = 0; i < chars.length; i++) cols.push(x);
      text += chars;
    }
    return { text, cols };
  };

  // pathLinkProvider underlines the path-shaped tokens on a line that the
  // consumer confirms exist. xterm asks per line, lazily, as the pointer
  // moves — so the probe is only ever run for lines someone is pointing
  // at, and the consumer caches the answers.
  const pathLinkProvider = (): ILinkProvider => ({
    provideLinks(y, callback) {
      const cells = lineCells(y);
      if (!cells || !cells.text) { callback(undefined); return; }
      PATH_TOKEN.lastIndex = 0;
      const found: { token: string; start: number; end: number }[] = [];
      for (let m = PATH_TOKEN.exec(cells.text); m; m = PATH_TOKEN.exec(cells.text)) {
        found.push({ token: m[0], start: m.index, end: m.index + m[0].length - 1 });
      }
      if (!found.length) { callback(undefined); return; }
      const probe = props.links?.probePaths;
      if (!probe) { callback(undefined); return; }
      probe(found.map((f) => f.token)).then((real) => {
        const ok = new Set(real);
        const links: ILink[] = [];
        for (const f of found) {
          if (!ok.has(f.token)) continue;
          const sx = cells.cols[f.start];
          const ex = cells.cols[f.end];
          if (sx === undefined || ex === undefined) continue;
          links.push({
            range: { start: { x: sx + 1, y }, end: { x: ex + 1, y } },
            text: f.token,
            activate: (ev, text) => { ev.preventDefault(); props.links?.openPath?.(text); },
          });
        }
        callback(links.length ? links : undefined);
      }).catch(() => callback(undefined));
    },
  });

  // holdFits suppresses every fit while a restored session's replay
  // is still parsing — xterm.write is async, and a ResizeObserver
  // tick (or font effect) landing mid-drain would refit to the
  // container before the replay rendered at the pty's old grid.
  // Cleared by the drain's write-callback in onMount.
  let holdFits = false;

  // Skip fit when the host is too small to address — the consumer
  // typically toggles tabs via display:none, which sends a 0×0
  // ResizeObserver tick. FitAddon would resize xterm to its 2×1
  // minimum and reflow the buffer through that tiny grid; growing
  // the host back never fully restores the lost wrap state, so
  // scrollback ends up effectively wiped on the next activation.
  // Skipping degenerate sizes keeps the buffer intact across
  // hide/show cycles.
  const safeFit = () => {
    if (!fit || holdFits) return;
    const r = hostEl.getBoundingClientRect();
    if (r.width < 10 || r.height < 10) return;
    try { fit.fit(); } catch { /* fit itself rejected; next tick will retry */ }
  };

  // xterm's DOM renderer measures each glyph's width with offsetWidth, which
  // is 0 while the terminal is display:none. A hidden terminal still renders
  // — it is blurred as you switch away from its tab, and a font change reaches
  // every tab — and a 0 width becomes letter-spacing of one whole cell, so the
  // first frame after it is shown drew its text double-spaced, and only
  // settled once xterm's own IntersectionObserver repainted a frame later.
  // These two reach into xterm 5.5 internals (the public API has no remeasure
  // and no synchronous render); if a later xterm renames them they no-op,
  // which is the old flash, not a break.
  const renderService = () =>
    (term as unknown as { _core?: { _renderService?: RenderServiceInternals } } | null)?._core?._renderService;
  const remeasureGlyphs = () => {
    renderService()?._renderer?.value?.handleCharSizeChanged?.();
  };
  const renderAllRows = () => {
    if (term) renderService()?._renderRows?.(0, term.rows - 1);
  };

  const applyFamily = (stack: string) => {
    if (!term || term.options.fontFamily === stack) return;
    term.options.fontFamily = stack;
    safeFit();
    reportResize();
  };

  const effectiveSize = () => clampSize(props.fontSize ?? TERM_DEFAULT_FONT_SIZE);

  // pasteWash inserts the wash clipboard at the cursor through
  // xterm's paste path (bracketed-paste aware, CR-normalized), after the
  // consumer's beforePaste filter has had its say.
  const pasteWash = () => {
    void washPasteText().then((text) => {
      if (text) void pasteFiltered(text);
    });
  };

  // pasteImage saves a pasted image beside the pty and pastes its path,
  // quoted for a shell. Only for the local router: a remote host's
  // terminal (docs/REMOTE.md) would get a path on the wrong machine.
  const pasteImage = async (file: File) => {
    if (origin !== 'local') {
      window.wash.log('warn', 'terminal', 'image paste into a remote terminal is not supported');
      return;
    }
    try {
      const path = await window.wash.clipboardSaveImage(file.type, new Uint8Array(await file.arrayBuffer()));
      void pasteFiltered(/^[\w@%+=:,./-]+$/.test(path) ? path : `'${path.replace(/'/g, `'\\''`)}'`);
    } catch (e) {
      window.wash.log('warn', 'terminal', `image paste: ${e}`);
    }
  };

  // pasteFiltered is the one place text enters the pty from the clipboard.
  // With no beforePaste hook it is a straight term.paste(); with one, the
  // hook decides what (if anything) lands.
  const pasteFiltered = async (text: string) => {
    if (!props.beforePaste) {
      term?.paste(text);
      return;
    }
    let out: string | null = text;
    try {
      out = await props.beforePaste(text, { bracketedPaste: decModes[2004] });
    } catch {
      // A broken filter must never eat the user's paste.
      out = text;
    }
    if (out) term?.paste(out);
  };

  // ---- terminal-mode tracking (see TermModes) ----

  const decModes: Record<number, boolean> = {};
  let keypad: boolean | undefined;
  const emitModes = () => props.onModesChanged?.({ dec: { ...decModes }, keypad });
  // noteDec records CSI ? … h/l. Always returns false so xterm's own
  // handler still runs — we observe the stream, never consume it.
  // Both handlers run inside xterm's escape-sequence parser (during
  // term.write()'s async parse loop). An uncaught throw here would
  // otherwise propagate into the parser and can leave it wedged for the
  // rest of the session with no trace — silent, permanent "no more
  // output" for this one terminal while the socket stays healthy
  // (docs/PTY_ROBUST.md). Always resolve to false (never consume the
  // sequence) even on error.
  const noteDec = (params: (number | number[])[], on: boolean): boolean => {
    try {
      let changed = false;
      for (const p of params) {
        const n = Array.isArray(p) ? p[0] : p;
        if (typeof n !== 'number' || n <= 0) continue;
        if (decModes[n] === on) continue;
        if (!(n in decModes) && Object.keys(decModes).length >= MAX_TRACKED_MODES) continue;
        decModes[n] = on;
        changed = true;
      }
      if (changed) emitModes();
    } catch (e) {
      window.wash.log('error', 'terminal', `noteDec threw: ${e}`, (e as Error)?.stack);
    }
    return false;
  };
  const noteKeypad = (on: boolean): boolean => {
    try {
      if (keypad !== on) {
        keypad = on;
        emitModes();
      }
    } catch (e) {
      window.wash.log('error', 'terminal', `noteKeypad threw: ${e}`, (e as Error)?.stack);
    }
    return false;
  };

  // Resync (docs/PTY_ROBUST.md, Fix B): the router suppressed live output
  // while this FE was behind (to avoid shipping a torn stream), and now
  // asks us to reset before it replays a realigned scrollback snapshot.
  // Reset the xterm to a clean state and re-seed the modes we've tracked
  // from the byte stream, so the snapshot bytes that arrive next (on the
  // same channel, in WS order) render correctly instead of being
  // concatenated mid-stream and leaving the terminal in a wrong mode.
  //
  // The reset goes through term.write() as RIS (ESC c) rather than
  // term.reset(). Both end in the same Terminal.reset() — xterm wires the
  // RIS escape to it — but the escape travels IN THE WRITE QUEUE, and
  // that is the whole point. xterm's write() is asynchronous: it buffers
  // and parses in timed chunks. term.reset() is synchronous, so a resync
  // arriving while a large replay is still parsing jumped the queue and
  // tore the buffer out from under the parser mid-drain. The visible
  // result was a terminal that stopped following its own output: ydisp
  // frozen near the top while ybase climbed to ~15k, so the viewport
  // showed a stale window forever, with every byte present and parsed
  // (docs/FLAKE_LOG.md 2026-08-08, term-wedge-recovery). Under a burst
  // heavy enough to trigger several resyncs in a second this happened
  // roughly one run in three.
  //
  // In-band, the reset lands exactly where it belongs in the stream: after
  // the live bytes that preceded it, before the snapshot that follows.
  // Which is the ordering this function's contract always claimed.
  const onResync = () => {
    if (!term) return;
    const seq = modesToSeq({ dec: { ...decModes }, keypad });
    writeOutput('\x1bc' + seq, true);
  };
  const unsubResync = channelId > 0
    ? window.wash.subscribeResyncFor(origin, channelId, onResync)
    : () => {};

  onMount(() => {
    const initialFamily = props.fontFamily ?? fontById(props.fontId).stack;
    // A restored session opens at the pty's existing grid so the
    // replay renders correctly; a fresh one fits to the container.
    const restoredGrid =
      (props.initialCols ?? 0) > 1 && (props.initialRows ?? 0) > 1
        ? { cols: props.initialCols, rows: props.initialRows }
        : undefined;
    ensureScrollbarStyles();
    term = new XTerm({
      ...restoredGrid,
      fontFamily: initialFamily,
      fontSize: effectiveSize(),
      theme: props.theme ?? termThemeFor(props.appearanceOverride ?? washAppearance()),
      cursorBlink: props.cursorBlink ?? true,
      cursorStyle: props.cursorStyle ?? 'block',
      macOptionIsMeta: IS_MAC,
      // The router keeps up to 4 MiB of output for a channel nobody is
      // reading (a closed lid, a refreshed tab), and replays it on
      // reattach. xterm's default of 1000 lines would throw most of that
      // away on arrival — ~80 KB at 80 columns — so the retained history
      // is raised to match. Lines are allocated as they arrive, so an
      // idle terminal pays nothing for the higher ceiling.
      scrollback: props.scrollback ?? TERM_SCROLLBACK_LINES,
      allowProposedApi: true,
      wordSeparator: TERM_WORD_SEPARATORS,
      // OSC 8 hyperlinks (ls --hyperlink, gcc, delta, rg, systemd) open the
      // way detected links do. Without a handler xterm falls back to a
      // confirm() popup and a bare window.open. file:// links go to
      // openPath as an absolute path; other schemes are not opened.
      linkHandler: {
        allowNonHttpProtocols: true,
        activate: (ev, uri) => {
          ev.preventDefault();
          if (/^https?:/i.test(uri)) {
            props.links?.openUrl?.(uri);
            return;
          }
          const path = /^file:/i.test(uri) ? parseOsc7(uri) : null;
          if (path) props.links?.openPath?.(path);
        },
      },
    });
    // Theme resolution, in priority order: an explicit `theme` prop (a
    // pinned named palette from the menubar's Theme menu) wins; else an
    // appearanceOverride pins dark/light; else follow the desktop pack's
    // appearance live. The effect tracks props.theme too, so switching
    // the pinned palette applies to the already-mounted xterm without a
    // remount. A signal bridges the pack subscription so the effect also
    // re-runs on a live pack change.
    {
      const [packAppearance, setPackAppearance] = createSignal(washAppearance());
      onCleanup(onAppearanceChange((a) => setPackAppearance(a)));
      createEffect(() => {
        if (!term) return;
        const th = props.theme ?? termThemeFor(props.appearanceOverride ?? packAppearance());
        term.options.theme = th;
        // The xterm grid is quantized to whole cells, but the host element
        // is the window's arbitrary height — so a strip below the last row
        // (and any right-edge remainder) shows hostEl's background. Paint it
        // the active theme's background so that dead space matches the
        // terminal instead of showing through. Re-runs on theme/appearance
        // change, keeping it in sync.
        if (hostEl && th.background) hostEl.style.background = th.background;
      });
    }
    // Clipboard keys are component-level so every terminal in wash
    // behaves the same (docs/CLIPBOARD.md); the consumer's customKeyHandler
    // runs after. Ctrl+Shift+C copies the selection. Plain Ctrl+V is handed
    // to the browser as its native paste (below), which arrives on xterm's
    // textarea as a paste event; Ctrl+Shift+V sends the ^V that takes.
    //
    // Plain copy without Shift is platform-split: on macOS Cmd+C copies
    // (Ctrl+C is left alone as SIGINT); elsewhere Ctrl+C copies WHEN a
    // selection exists and otherwise falls through to xterm as SIGINT.
    // After a PC Ctrl+C copy we clear the selection so a second Ctrl+C
    // interrupts (matching Windows Terminal / GNOME-on-selection).
    term.attachCustomKeyEventHandler((ev: KeyboardEvent) => {
      try {
        return handleCustomKeyEvent(ev);
      } catch (e) {
        // Never let a throw here (ours or props.customKeyHandler's) escape
        // into xterm's key handling — treat it as "let xterm handle it"
        // rather than risk wedging this terminal's input silently.
        window.wash.log('error', 'terminal', `customKeyHandler threw: ${e}`, (e as Error)?.stack);
        return true;
      }
    });
    const handleCustomKeyEvent = (ev: KeyboardEvent): boolean => {
      if (ev.type === 'keydown' && (ev.key === 'C' || ev.key === 'c')) {
        if (ev.ctrlKey && ev.shiftKey) {
          const sel = term?.getSelection();
          if (sel) {
            washCopyText(sel);
            return false;
          }
        } else if (isMac && ev.metaKey && !ev.ctrlKey) {
          const sel = term?.getSelection();
          if (sel) {
            washCopyText(sel);
            return false;
          }
        } else if (!isMac && ev.ctrlKey && !ev.shiftKey && !ev.altKey && !ev.metaKey) {
          const sel = term?.getSelection();
          if (sel) {
            washCopyText(sel);
            term?.clearSelection();
            return false;
          }
          // No selection: let Ctrl+C through as SIGINT.
        }
      }
      // Ctrl+Shift+V: the literal ^V plain Ctrl+V no longer sends — vim's
      // visual block, bash's quoted-insert.
      if (ev.type === 'keydown' && ev.ctrlKey && ev.shiftKey && !ev.altKey && !ev.metaKey && (ev.key === 'V' || ev.key === 'v')) {
        term?.input('\x16', true);
        return false;
      }
      // Plain Ctrl+V off macOS: let the browser paste. xterm would turn it
      // into ^V for the program and cancel the keydown, so the browser
      // never fired its paste — bash took it as quoted-insert and ate the
      // next key, Claude Code as "paste an image" from the box's clipboard,
      // and nothing ever pasted. Returning false skips xterm's handling
      // without cancelling, so the native paste runs: no permission
      // prompt, and it goes through onNativePaste. A literal ^V is
      // Ctrl+Shift+V, above.
      if (!isMac && ev.type === 'keydown' && ev.ctrlKey && !ev.shiftKey && !ev.altKey && !ev.metaKey && (ev.key === 'v' || ev.key === 'V')) {
        return false;
      }
      return props.customKeyHandler ? props.customKeyHandler(ev) : true;
    };
    if (props.onModesChanged || props.initialModes) {
      term.parser.registerCsiHandler({ prefix: '?', final: 'h' }, (p) => noteDec(p, true));
      term.parser.registerCsiHandler({ prefix: '?', final: 'l' }, (p) => noteDec(p, false));
      term.parser.registerEscHandler({ final: '=' }, () => noteKeypad(true));
      term.parser.registerEscHandler({ final: '>' }, () => noteKeypad(false));
    }
    fit = new FitAddon();
    term.loadAddon(fit);
    search = new SearchAddon();
    term.loadAddon(search);
    // Unicode 11 widths. Without it xterm measures emoji and much of CJK
    // with Unicode 6 tables, so a starship / powerlevel prompt or any
    // TUI that draws with them lands its columns one cell out and the
    // whole line smears. Registering the provider is not enough — the
    // active version has to be switched to it.
    if (props.onBell) term.onBell(() => props.onBell?.());
    term.loadAddon(new Unicode11Addon());
    term.unicode.activeVersion = '11';
    // Links. Both halves are opt-in: nothing is registered unless the
    // consumer supplied the corresponding callback, so a terminal with no
    // `links` prop behaves exactly as before.
    if (props.links?.openUrl) {
      // TERM_URL_RE replaces the addon's own pattern, which stops at the
      // first ( ) ! * or ' and hands back a truncated URL — see term-url.ts.
      term.loadAddon(new WebLinksAddon((ev, uri) => {
        ev.preventDefault();
        props.links?.openUrl?.(uri);
      }, { urlRegex: TERM_URL_RE }));
    }
    if (props.links?.probePaths) term.registerLinkProvider(pathLinkProvider());
    // Cursor preference, applied live so a menu change does not need a
    // remount (which would drop the scrollback).
    createEffect(() => {
      if (!term) return;
      term.options.cursorStyle = props.cursorStyle ?? 'block';
      term.options.cursorBlink = props.cursorBlink ?? true;
      term.options.scrollback = props.scrollback ?? TERM_SCROLLBACK_LINES;
    });
    term.open(hostEl);
    // The left/right inset (so the first and last columns aren't jammed
    // against the window edge) goes on the .xterm ELEMENT, not on the host
    // div. FitAddon computes the grid from the host's computed width MINUS
    // the xterm element's padding — a host that is padded instead is
    // invisible to that arithmetic, and `box-sizing: border-box` makes the
    // host report its full outer width anyway. The old placement sized the
    // grid ~20px too wide, and the surplus column painted over the
    // scrollbar (scrollbars.ts).
    //
    // .xterm is position:relative, so .xterm-viewport (absolute, inset 0)
    // still spans the padding box: the scrollbar sits at the true right
    // edge while the text is inset. That is the layout we want.
    term.element!.style.padding = `0 ${TERM_INSET_PX}px`;
    // Replaying an old TUI's probes must not type xterm's answers into
    // today's shell. Consume query instructions in the parser, so even
    // keys that look like responses (e.g. modified F3) still get through.
    const consumeReplayQuery = () => replaying;
    term.parser.registerCsiHandler({ final: 'c' }, consumeReplayQuery); // DA
    term.parser.registerCsiHandler({ prefix: '>', final: 'c' }, consumeReplayQuery);
    for (const prefix of ['', '?']) {
      term.parser.registerCsiHandler({ prefix, final: 'n' }, consumeReplayQuery); // DSR / cursor
      term.parser.registerCsiHandler({ prefix, intermediates: '$', final: 'p' }, consumeReplayQuery); // DECRQM
    }
    term.parser.registerDcsHandler({ intermediates: '$', final: 'q' }, consumeReplayQuery); // DECRQSS
    term.parser.registerCsiHandler({ final: 't' }, ([op]) =>
      replaying && (op === 14 || op === 16 || op === 18)); // window size
    term.onData((s) => {
      // Focus tracking and palette changes must still take effect. A
      // single OSC can both change and query colors, so discard only the
      // reports these instructions generate, not the instructions.
      if (replaying && (s === '\x1b[I' || s === '\x1b[O' || /^\x1b\](?:4;\d+|1[012]);rgb:/.test(s))) return;
      try {
        const bytes = encoder.encode(s);
        if (channelId > 0) {
          // interactive=true: keystrokes must not queue behind another
          // app's bulk traffic (ws.ts sendRaw) on the way to the router,
          // and must classify correctly in link-health stats.
          window.wash.writeRawFor(origin, channelId, bytes, true);
          lastTxAt = Date.now();
          awaitingOutput = true;
        } else {
          props.onInput?.(bytes);
        }
      } catch (e) {
        // An exception here would otherwise silently wedge this
        // terminal's input path with no trace (docs/PTY_ROBUST.md).
        window.wash.log('error', 'terminal', `onData threw: ${e}`, (e as Error)?.stack);
      }
    });
    // OSC window title (set by the shell's PROMPT_COMMAND, vim, ssh, …)
    // bubbles to the consumer so it can label the tab.
    if (props.onTitle) term.onTitleChange((t) => props.onTitle?.(t));
    // OSC 7 — the shell's cwd. Observed, never consumed (return false so
    // xterm's default handling, which is nothing, still runs); wrapped so a
    // throw can never wedge the parser (see noteDec).
    if (props.onCwd) {
      term.parser.registerOscHandler(7, (data) => {
        try {
          const cwd = parseOsc7(data);
          if (cwd !== null) props.onCwd?.(cwd);
        } catch (e) {
          window.wash.log('error', 'terminal', `onCwd threw: ${e}`, (e as Error)?.stack);
        }
        return false;
      });
    }
    // OSC 52 — a TUI that owns the mouse copies its own selection this way
    // (see term-osc52.ts). Arrives outside any user gesture, so the system
    // clipboard write may be refused (Firefox); the wash clipboard always
    // takes it.
    term.parser.registerOscHandler(52, (data) => {
      try {
        const text = parseOsc52(data);
        if (text) washCopyText(text);
      } catch (e) {
        window.wash.log('error', 'terminal', `OSC 52 threw: ${e}`, (e as Error)?.stack);
      }
      return true;
    });
    // Notifications. Registered regardless of onNotify so the sequences
    // never fall through to xterm (which would ignore them anyway).
    const osc99 = new Osc99();
    const notifyVia = (id: number, parse: (data: string) => TermNotification | null) =>
      term!.parser.registerOscHandler(id, (data) => {
        try {
          const n = parse(data);
          if (n) props.onNotify?.(n);
        } catch (e) {
          window.wash.log('error', 'terminal', `OSC ${id} threw: ${e}`, (e as Error)?.stack);
        }
        return true;
      });
    notifyVia(9, parseOsc9);
    notifyVia(777, parseOsc777);
    notifyVia(99, (data) => osc99.feed(data));

    // Highlighting sets the wash selection (docs/CLIPBOARD.md): xterm keeps
    // its own selection model (not a DOM selection), so the shell's
    // document-wide reader can't see it and it is reported here, on the
    // release that ends it. It never touches the clipboard: copying is
    // Ctrl+C or the menu.
    const onMouseUp = (ev: MouseEvent) => {
      if (ev.button !== 0) return;
      const sel = term?.getSelection();
      if (sel) washSetSelection(sel);
    };
    hostEl.addEventListener('mouseup', onMouseUp);
    onCleanup(() => {
      hostEl.removeEventListener('mouseup', onMouseUp);
    });

    // Native paste (Ctrl+V, the browser's own Edit▸Paste) goes straight to
    // xterm's textarea. Intercept it in the capture phase so it takes the
    // same road as every other paste: the "last change wins" rule picks
    // between this box's clipboard and the wash clipboard (resolvePaste),
    // then the consumer's smart-paste filter. A paste holding an image
    // and no text is saved to a file on the router's host and its path
    // pasted — the terminal can't take the bytes, a CLI can take a file.
    const onNativePaste = (ev: ClipboardEvent) => {
      const text = ev.clipboardData?.getData('text/plain') ?? '';
      if (text) {
        ev.preventDefault();
        ev.stopPropagation();
        void pasteFiltered(resolvePaste(text));
        return;
      }
      const image = Array.from(ev.clipboardData?.items ?? []).find((i) => i.kind === 'file' && i.type.startsWith('image/'));
      const file = image?.getAsFile();
      if (!file) return;
      ev.preventDefault();
      ev.stopPropagation();
      void pasteImage(file);
    };
    hostEl.addEventListener('paste', onNativePaste, true);
    onCleanup(() => hostEl.removeEventListener('paste', onNativePaste, true));

    // A paste-selection gesture (middle-click, Alt+right-click, left+right,
    // the menu) — dispatched by the shell at whatever it landed on.
    const onPasteSelection = (ev: Event) => {
      const text = (ev as PasteSelectionEvent).detail?.text;
      if (!text) return;
      ev.preventDefault();
      term?.focus();
      void pasteFiltered(text);
    };
    hostEl.addEventListener(PASTE_SELECTION_EVENT, onPasteSelection);
    onCleanup(() => hostEl.removeEventListener(PASTE_SELECTION_EVENT, onPasteSelection));

    if (channelId > 0) {
      const stallCheck = window.setInterval(() => {
        if (!awaitingOutput) return;
        const now = Date.now();
        if (now - lastTxAt < STALL_MS) return;
        if (now - lastNudgeAt < STALL_MS) return; // already nudged; don't spam
        lastNudgeAt = now;
        window.wash.log(
          'warn',
          'terminal',
          `channel ${channelId} stalled: no output ${Math.round((now - lastTxAt) / 1000)}s after input — nudging resync`,
        );
        props.onStalled?.();
        window.wash.nudgeChannelFor(origin, channelId);
      }, 2000);
      onCleanup(() => window.clearInterval(stallCheck));
    }

    // Test hook: expose the live Terminal on the host element so
    // playwright specs can read the buffer without traversing
    // framework internals.
    (hostEl as unknown as { __washTerm: XTerm }).__washTerm = term;

    // Defer fit + flush by one frame: xterm measures the host in
    // open() but the layout pass that gives the host its real size
    // hasn't run yet on first mount. requestAnimationFrame fires
    // after layout, so fit() sees the true cell count.
    //
    // Order depends on the mount kind. Fresh session: fit first so
    // initial output paints into the real viewport, not the 80×24
    // default. Restored session (initialCols/Rows set): drain the
    // replay FIRST, at the pty's old grid — the bytes hard-wrap at
    // that width — then fit; xterm reflows soft-wrapped lines to the
    // live container. Persisted modes are re-seeded ahead of either
    // drain so alt-screen replay content lands in the right buffer.
    const restored = !!restoredGrid;
    holdFits = restored;
    requestAnimationFrame(() => {
      if (props.initialModes) {
        const seq = modesToSeq(props.initialModes);
        if (seq) writeOutput(seq, true);
      }
      if (!restored) safeFit();
      const drain = pending ?? [];
      pending = null;
      const finish = () => {
        if (restored) {
          holdFits = false;
          safeFit();
        }
        reportResize();
        props.onReady?.({
          focus: () => term?.focus(),
          fit: () => { safeFit(); reportResize(); },
          write: (data) => term?.write(data),
          cols: () => term?.cols ?? 0,
          rows: () => term?.rows ?? 0,
          xterm: () => term,
          modes: () => ({ dec: { ...decModes }, keypad }),
          copySelection: () => {
            const sel = term?.getSelection();
            if (!sel) return false;
            washCopyText(sel);
            return true;
          },
          paste: () => pasteWash(),
          pasteText: (text: string) => { if (text) term?.paste(text); },
          selectAll: () => term?.selectAll(),
          clearScreen: () => term?.clear(),
          hasSelection: () => !!term?.hasSelection(),
          proposeGrid,
          findNext: (q, o) => (q && search ? search.findNext(q, searchOptions(o)) : false),
          findPrevious: (q, o) => (q && search ? search.findPrevious(q, searchOptions(o)) : false),
          clearSearch: () => search?.clearDecorations(),
          onSearchResults: (cb) => {
            const d = search?.onDidChangeResults((r) => cb(r));
            return () => d?.dispose();
          },
        });
      };
      // Reflow only after the restored grid has finished parsing.
      const waitForDrain = restored && drain.length > 0;
      drain.forEach(({ bytes, replay }, i) => {
        writeOutput(bytes, replay, waitForDrain && i === drain.length - 1 ? finish : undefined);
      });
      if (!waitForDrain) finish();
    });

    // A host coming back from display:none (a background tab brought
    // forward, a minimized window restored) repaints with fresh glyph
    // metrics in THIS observer tick, which runs before the frame paints.
    let hidden = true;
    const ro = new ResizeObserver((entries) => {
      const box = entries[entries.length - 1]?.contentRect;
      const nowHidden = !box || box.width < 10 || box.height < 10;
      const revealed = hidden && !nowHidden;
      hidden = nowHidden;
      if (revealed) remeasureGlyphs();
      safeFit();
      if (revealed) renderAllRows();
      reportResize();
    });
    ro.observe(hostEl);

    onCleanup(() => {
      ro.disconnect();
      unsub();
      unsubResync();
      term?.dispose();
      term = null;
      fit = null;
      search = null;
    });
  });

  // Live font-size: re-fit so the cell grid (and the PTY resize it
  // triggers) tracks the new metrics.
  createEffect(() => {
    const size = effectiveSize();
    if (!term || term.options.fontSize === size) return;
    term.options.fontSize = size;
    safeFit();
    reportResize();
  });

  // Live font-family. For a bundled font that isn't loaded yet we
  // first render the plain fallback stack, kick the woff2 load, then
  // swap to the custom-family stack once it resolves — the changed
  // string forces xterm to remeasure with the real glyphs.
  createEffect(() => {
    if (props.fontFamily !== undefined) {
      applyFamily(props.fontFamily);
      return;
    }
    const f = fontById(props.fontId);
    if (!f.family || loadedFonts.has(f.id)) {
      applyFamily(f.stack);
      return;
    }
    applyFamily(TERM_FALLBACK_STACK);
    void ensureFontLoaded(f).then(() => {
      // Guard against a fast re-selection landing here stale.
      if (fontById(props.fontId).id === f.id) applyFamily(f.stack);
    });
  });

  // ---- right-click: the wash menu ----
  //
  // Right-click is the same everywhere in wash (docs/CLIPBOARD.md): plain
  // opens this menu, Shift gives the browser's (the shell stops it before
  // it gets here), Alt pastes the selection (the shell again, through
  // onPasteSelection). It used to paste, PuTTY-style, and to copy when a
  // selection was live — and a selection outlives the release that made
  // it, so a right-click meant to paste copied instead.
  const onCtx = (ev: MouseEvent) => {
    if (props.contextMenu === false) return;
    ev.preventDefault();
    setHasSel(!!term?.hasSelection());
    setMenu({ x: ev.clientX, y: ev.clientY });
  };

  // Menu Copy/Paste ride the wash clipboard helpers: washCopyText
  // mirrors to the system clipboard while the click gesture is live;
  // pasteWash reads the system clipboard where it can and lets the "last
  // change wins" rule choose, then goes through term.paste() so the text
  // rides the same path as typed input and honors bracketed-paste mode.
  const doCopy = () => {
    const sel = term?.getSelection() ?? '';
    if (sel) washCopyText(sel);
    setMenu(null);
  };

  const doPaste = () => {
    term?.focus();
    pasteWash();
    setMenu(null);
  };

  const doPasteSelection = () => {
    setMenu(null);
    const text = washSelectionText();
    if (!text) return;
    term?.focus();
    void pasteFiltered(text);
  };

  const doSelectAll = () => {
    setMenu(null);
    term?.selectAll();
    const sel = term?.getSelection();
    if (sel) washSetSelection(sel);
  };

  return (
    <>
      <div
        ref={hostEl!}
        // NO padding here — see TERM_INSET_PX. The inset lives on the
        // .xterm element itself, because that is the one FitAddon
        // subtracts when it sizes the grid.
        style={{ width: '100%', height: '100%', 'box-sizing': 'border-box' }}
        onContextMenu={onCtx}
      />
      <Show when={menu()}>
        {(m) => (
          <Menu
            x={m().x}
            y={m().y}
            onDismiss={() => setMenu(null)}
            data-testid="term-context-menu"
          >
            <MenuItem
              label="Copy"
              trailing={<ShortcutHint action="copy" />}
              disabled={!hasSel()}
              data-testid="term-ctx-copy"
              onClick={doCopy}
            />
            <MenuItem
              label="Paste"
              trailing={<ShortcutHint action="paste" />}
              data-testid="term-ctx-paste"
              onClick={doPaste}
            />
            <MenuItem
              label="Paste selection"
              trailing={<ShortcutHint action="paste-selection" />}
              disabled={!washSelectionText()}
              data-testid="term-ctx-paste-selection"
              onClick={doPasteSelection}
            />
            <MenuSeparator />
            <MenuItem
              label="Select all"
              data-testid="term-ctx-select-all"
              onClick={doSelectAll}
            />
            <Show when={props.menuExtras}>
              <MenuSeparator />
              {props.menuExtras!(() => setMenu(null))}
            </Show>
          </Menu>
        )}
      </Show>
    </>
  );
};
