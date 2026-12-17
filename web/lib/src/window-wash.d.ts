// Ambient declaration for `window.wash` — the shell-provided API
// every wash web app uses to talk back to the router. Living in
// @wash/ui means importing `@wash/ui` in any app picks up the type
// automatically, so this is the one declaration apps share.
//
// The implementation lives in web/shell/src/main.tsx; this file is
// the single source of truth for the type.
//
// This file is loaded via the triple-slash reference in index.ts.
// Keeping it as a pure ambient declaration (no `export {}`) means
// the rollup bundler doesn't try to resolve a runtime module here.

// Recipient mirrors wire.Recipient — exactly one field set. AppID
// works only for singleton-instancing apps (router spawns on demand
// when not yet running); InstanceID is a direct address.
type WashRecipient =
  | { app_id: string }
  | { instance_id: string };

interface WashCatalogApp {
  id: string;
  name: string;
  icon?: string;
  /** Brand color (CSS color) for the launcher icon; the wire carries it
   * (wire.ShellCatalogApp.Accent) and the shell's own catalog type has
   * always had it. */
  accent?: string;
  surface: 'window' | 'desktop';
  instancing: 'multi' | 'single' | 'singleton';
  disabled?: boolean;
  reason?: string;
  /**
   * When set, the launcher renders an additional synthetic row that
   * spawns the app via wash-priv. Mirrors the BE-side manifest field.
   */
  root_variant?: {
    name?: string;
    icon?: string;
    args?: string[];
  };
}

// WashPanelDesc is one app-supplied settings panel (catalog `panels`
// list). The settings app renders a section per descriptor and calls
// loadSettingsPanel(app_id) to define + mount the element on demand.
interface WashPanelDesc {
  app_id: string;
  section: string;
  element: string;
  icon?: string;
  order?: number;
}

interface WashWindowInfo {
  isRoot?: boolean;
  // Origin (router) the window belongs to; '' / 'local' for this machine,
  // a remote host's origin for a tunnelled window. Pair (origin, windowID)
  // is the only unique window identity — ids are per-router.
  origin: string;
  windowID: number;
  taskTitle?: string;
  instanceID: string;
  appID: string;
  element: string;
  icon?: string;
  title: string;
  focused: boolean;
  // attention: this window's app says it needs the human — an agent
  // blocked on a permission question, a job that stopped. The router
  // clears it as soon as the window is focused, so a pill can pulse for
  // it without the app having to remember to switch it off
  // (docs/AGENT_UX.md N6).
  attention: boolean;
  state: 'normal' | 'minimized' | 'maximized';
  x: number;
  y: number;
  w: number;
  h: number;
  viewport: { vx: number; vy: number };
}

interface WashWindowContext extends WashWindowInfo {
  contentSource: 'app' | 'backing-store' | 'none';
  content?: unknown;
  contentError?: string;
}

interface WashActivityIntent {
  kind: 'focus' | 'resume' | 'open' | string;
  origin?: string;
  app_id?: string;
  instance_id?: string;
  window_id?: number;
  session_id?: string;
  row_key?: string;
  path?: string;
}

interface WashActivityEntry {
  ts: number;
  seq: number;
  host: string;
  kind: string;
  app?: string;
  instance?: string;
  window?: number;
  title?: string;
  line: string;
  truncated?: boolean;
  ref?: Record<string, unknown>;
  intent?: WashActivityIntent;
}

interface WashActivityStats {
  enabled: boolean;
  days: number;
  bytes: number;
  dropped: number;
  today: Record<string, number>;
  seq: number;
  path?: string;
}

interface WashActivityQuery {
  from?: number;
  to?: number;
  kinds?: string[];
  apps?: string[];
  text?: string;
  limit?: number;
  cursor?: string;
}

interface WashActivityPage {
  host: string;
  entries: WashActivityEntry[];
  cursor?: string;
}

/** One look at one instance (docs/COMMANDER.md §4). */
interface WashObservation {
  /** which holding answered: the router's (export, pty-tail, app-state) or
   *  the shell's fallbacks for an eligible app it held nothing for
   *  (provider = the app's Content API, dom = the window's rendered text) */
  source: 'export' | 'pty-tail' | 'app-state' | 'provider' | 'dom' | 'none';
  /** the app may be observed at all (its manifest is auto or export) */
  eligible?: boolean;
  /** moves whenever content would; opaque */
  revision?: string;
  content_type?: string;
  content?: string;
  truncated?: boolean;
  captured_at: number;
  window?: { app: string; instance_id: string; window_id?: number; title?: string; state?: string; focused?: boolean };
  /** the origin it came from ('local' for the seat's own host) */
  host: string;
}

type WashLogLevel = 'error' | 'warn' | 'info' | 'debug';

// Mirrors web/shell/src/ws.ts ConnState.
type WashConnState = 'connecting' | 'open' | 'reconnecting' | 'closed' | 'unauthenticated';

// Link-health telemetry (docs/QOS.md). The router pushes per-class
// throughput + the session running totals ~1/s; the shell folds in
// FE-derived rates, the WS send-buffer backlog, and reconnect count.
// Per-class arrays are indexed [Interactive, Bulk, Background, Control].
interface WashLinkSnapshot {
  tx_bytes: number[];
  tx_frames: number[];
  queue_full: number[];
  dropped: number[];
  depth_hi: number[];
  depth: number[];
  credit_stalls: number;
  credit_wait_ns: number;
  rx_bytes: number;
  rx_frames: number;
  raw_bytes: number;
  wire_bytes: number;
  display_tx_bytes: number;
  display_tx_frames: number;
  /**
   * FE-bound traffic split by the app that produced it, sorted by app id.
   * PARTIAL by construction: only frames with an app behind them can be
   * attributed, so these sum to less than tx_bytes — the difference is
   * the router's own lifecycle traffic. Absent when nothing has been
   * attributed yet.
   */
  apps?: WashAppClassStats[];
}

interface WashAppClassStats {
  app_id: string;
  tx_bytes: number[];
  tx_frames: number[];
}

interface WashLinkHealth {
  live: WashLinkSnapshot;    // current connection (cumulative)
  session: WashLinkSnapshot; // session running totals (banked + live)
  connects: number;
  uptimeMs: number;
  rateDownBps: number; // instant router→browser throughput
  peakDownBps: number;
  rateUpBps: number;   // instant browser→router throughput
  displayBitrateBps: number; // instant display video bitrate, bits/s
  displayPeakBitrateBps: number;
  displayFps: number; // instant display video frames/s
  displayPeakFps: number;
  bufferedAmount: number; // WS send-buffer backlog (browser→router)
  reconnects: number;     // FE-observed reconnects this page-load
  status: 'ok' | 'warn' | 'bad';
}

/**
 * One host's awareness state: service name ("notify" | "bulk" | "priv" |
 * "net" | "audio" | "agent") → that service's latest snapshot. Bodies are
 * opaque at this layer; each rail widget knows its own service's shape.
 */
type WashHostServices = ReadonlyMap<string, unknown>;

/** The merged awareness map: origin → service → snapshot. */
type WashHostgwMap = ReadonlyMap<string, WashHostServices>;

interface WashGlobals {
  sendAppMsg(instanceID: string, data: unknown): void;
  sendAppMsgTo(recipient: WashRecipient, data: unknown): void;
  catalog(): WashCatalogApp[];
  onCatalog(cb: (apps: WashCatalogApp[]) => void): () => void;
  // Fetch a static asset (theme wallpaper, icon, …) from the router's
  // asset FS over the WS bus (the asset.read channel) — transport-
  // agnostic, so it works in the in-browser VM where HTTP/ingress
  // don't. Path is rooted at the asset namespace (e.g.
  // "wallpapers/midnight.svg"); resolves from the runtime drop spot
  // (~/.config/wash/assets) or the embedded chrome.
  // bytes are ArrayBuffer-backed: callers hand them straight to Blob, which
  // rejects the SharedArrayBuffer-backed Uint8Array the bare type allows.
  fetchAsset(path: string): Promise<{ bytes: Uint8Array<ArrayBuffer>; mime: string }>;
  // Remote-host APIs (docs/REMOTE.md §6.1), used by wash-connect.
  // catalogFor returns the apps a connected origin advertises (LOCAL or a
  // remote host reached over an ssh -L tunnel); onRemoteCatalog fires when
  // any remote catalog changes (apps empty on disconnect). launchOn asks
  // the router at `origin` to spawn appID — the only launch path for a
  // remote host, which runs --no-session. attachRemote/detachRemote open
  // and tear down the second connection the supervisor's endpoint points
  // at, compositing the host's windows into this desktop.
  catalogFor(origin: string): WashCatalogApp[];
  onRemoteCatalog(cb: (ev: { origin: string; apps: WashCatalogApp[] }) => void): () => void;
  // summonModal raises a modal-surface app the user asked for, on the host
  // that owns it (docs/SIDEBAR.md M4). Returns false when that host has no
  // such modal, so the caller can fall back rather than blur the screen
  // over nothing. A modal never appears any other way.
  summonModal(origin: string, appID: string): boolean;
  launchOn(origin: string, appID: string): void;
  // focusOrLaunch is launchOn's door-shaped sibling (docs/AGENT_UX.md N1):
  // raise that host's window for the app if one is open, and only spawn
  // when none is. Sidebar doors and per-host rows use this — clicking
  // "open X on B" four times should show you X on B, not four copies of
  // it. With several open it cycles, newest first.
  focusOrLaunch(origin: string, appID: string): void;
  attachRemote(origin: string, url?: string): void;
  detachRemote(origin: string): void;
  // App-supplied settings panels. loadSettingsPanel fetches+imports the
  // panel bundle so its custom element is defined; the promise resolves
  // once it's mountable. Used by the settings app to host panels other
  // apps supply (see docs/SETTINGS.md).
  settingsPanels(): WashPanelDesc[];
  onSettingsPanels(cb: (panels: WashPanelDesc[]) => void): () => void;
  loadSettingsPanel(appID: string): Promise<void>;
  displayScaleMode(): 'auto' | '1' | '2';
  setDisplayScaleMode(mode: 'auto' | '1' | '2'): 'auto' | '1' | '2';
  windows(): WashWindowInfo[];
  /** Snapshot window metadata plus each app's Content API or saved-state fallback. */
  windowContexts(options?: { excludeInstance?: string }): WashWindowContext[];
  onWindowsChanged(cb: (windows: WashWindowInfo[]) => void): () => void;
  // origin (optional) addresses the intent to a specific router. Window ids
  // are per-router, so two origins routinely share id 1; pass the window's
  // origin (from WashWindowInfo / props.origin) when known so a remote
  // window's drag/focus doesn't land on the same-id local window. Omitted →
  // resolved by bare id against the merged window list.
  focusWindow(id: number, origin?: string): void;
  closeWindow(id: number, origin?: string): void;
  // quitWindow ends the window's app without asking it (no close
  // handshake): unsaved work is lost. The taskbar menu's Quit.
  quitWindow(id: number, origin?: string): void;
  // openWindowMenu opens the window's own titlebar menu at viewport
  // (x, y), with the taskbar's extras (Move to 0,0, Quit).
  openWindowMenu(id: number, x: number, y: number, origin?: string): void;
  // Window layouts (docs/WM_LAYOUT.md). openLayoutMenu opens the Layout
  // menu for viewport cell (vx, vy) at screen (x, y) — the desktop, taskbar
  // and pager's right-click. cellLayout is the cell's layout string, or null
  // when it floats; setCellLayout sets one (a layout string, e.g. "r2" or
  // "r[c2 c2]") or, with null, floats the cell again.
  openLayoutMenu(vx: number, vy: number, x: number, y: number): void;
  cellLayout(vx: number, vy: number): string | null;
  setCellLayout(vx: number, vy: number, shape: string | null): void;
  // packIds names the theme packs this desktop ships, or null for all of
  // them. A size-trimmed build (the in-browser VM) carries only some
  // wallpapers; @wash/ui's availablePacks/getPack filter on this.
  packIds(): string[] | null;
  moveWindow(id: number, x: number, y: number, origin?: string): void;
  resizeWindow(id: number, w: number, h: number, origin?: string): void;
  minimizeWindow(id: number, origin?: string): void;
  maximizeWindow(id: number, origin?: string): void;
  restoreWindow(id: number, origin?: string): void;
  // Virtual-desktop viewport API. The shell pans a viewport-sized
  // camera over a VIEWPORTS_PER_AXIS² plane; setViewport switches
  // cells with a CSS transition.
  viewports(): { perAxis: number };
  getViewport(): { vx: number; vy: number };
  setViewport(vx: number, vy: number): void;
  onViewport(cb: (vp: { vx: number; vy: number }) => void): () => void;
  onScreenSize(cb: (s: { w: number; h: number }) => void): () => void;
  // Link-health telemetry (docs/QOS.md): per-class throughput + session
  // running totals + derived rates/health. The desktop info panel + the
  // About screen render it. null until the first link.stats arrives.
  linkStats(): WashLinkHealth | null;
  onLinkStats(cb: (h: WashLinkHealth) => void): () => void;
  // Lifecycle state of the LOCAL shell link (web/shell ws.ts ConnState).
  // onConnState fires with the current state immediately, then on every
  // transition. Ingress consumers (ingress-heal.ts) use a down → 'open'
  // transition as the cue to re-check their /app/<token>/ path, and never
  // ask their BE for a fresh token while it is not 'open'.
  connState(): WashConnState;
  onConnState(cb: (s: WashConnState) => void): () => void;
  /** Activity journal (docs/COMMANDER.md §3). Every host journals itself;
   *  entries carry the origin they came from as `host`. */
  activityQuery(origin: string | undefined, q?: WashActivityQuery): Promise<WashActivityPage>;
  activityQueryAll(q?: WashActivityQuery): Promise<WashActivityPage[]>;
  activityStats(origin?: string): Promise<WashActivityStats>;
  activityClear(origin?: string): Promise<void>;
  onActivity(cb: (e: WashActivityEntry) => void): () => void;
  /** Observe one instance (docs/COMMANDER.md §4): an app export, a
   *  terminal's scrollback tail, or its saved state, redacted by its
   *  router; else the app's FE provider or the window's text. instanceID
   *  is a WashWindowInfo id (origin-tagged) or the bare id; origin names
   *  whose instance it is (undefined = local, or taken from the id). */
  observe(origin: string | undefined, instanceID: string, maxBytes?: number): Promise<WashObservation>;
  // Host-awareness state, merged across hosts (docs/SIDEBAR.md M1): every
  // router runs com.wash.hostgw, which republishes its own host's
  // background-service snapshots; the shell tags each by the origin it
  // arrived from. The right rail reads this to answer "what needs me, and
  // where" for LOCAL and remote hosts alike.
  //
  // Read-only, and full-replace: each push replaces one (origin, service)
  // cell wholesale, so consumers recompute from the snapshot rather than
  // incrementing counters. A host that detaches loses its whole entry.
  // Control is NOT here — it lives in the owning app, reached with
  // launchOn(origin, appID).
  hostgwState(): WashHostgwMap;
  onHostgwState(cb: (m: WashHostgwMap) => void): () => void;
  log(level: WashLogLevel, source: string, msg: string, stack?: string): void;
  openRawChannel(channelID: number, onBytes: (bytes: Uint8Array) => void): () => void;
  // interactive=true tags the frame CLASS_INTERACTIVE instead of the
  // default CLASS_BULK — use for latency-sensitive writes (terminal
  // keystrokes) so they don't queue behind another app's bulk traffic and
  // so link-health stats classify them correctly.
  writeRaw(channelID: number, bytes: Uint8Array, interactive?: boolean): void;
  // Origin-scoped raw API (docs/REMOTE.md §4): an app that can run on a
  // remote host routes its raw channels (pty, file stream) to that host's
  // connection via these, passing its props.origin — bare openRawChannel/
  // writeRaw above always address the LOCAL router.
  // replay marks the single scrollback snapshot after a channel reset.
  openRawChannelFor(origin: string, channelID: number, onBytes: (bytes: Uint8Array, replay: boolean) => void): () => void;
  // Resync (docs/PTY_ROBUST.md, Fix B): register a callback the shell runs
  // when the router asks to reset this channel's terminal before replaying
  // a scrollback snapshot. Returns an unsubscribe fn.
  subscribeResyncFor(origin: string, channelID: number, onResync: () => void): () => void;
  writeRawFor(origin: string, channelID: number, bytes: Uint8Array, interactive?: boolean): void;
  rawBufferedAmountFor(origin: string): number;
  // Sends a zero-byte credit grant for channelID. Harmless no-op on the
  // credit ledger, but it makes the router re-check whether the channel is
  // "behind" and, if so, resync it (docs/PTY_ROBUST.md, Fix B) — a safe
  // self-heal nudge for a terminal that looks stalled under a healthy
  // socket (Fix D). See terminal.tsx's stall watchdog.
  nudgeChannelFor(origin: string, channelID: number): void;
  // Bytes queued in the shell socket's send buffer. A bulk producer
  // streaming over writeRaw (e.g. fm's upload) polls this to pace
  // itself, so it doesn't head-of-line block control frames (like a
  // cancel) behind its data. 0 on transports that don't expose it.
  rawBufferedAmount(): number;
  // Router-held clipboard — the wash-internal clipboard every app
  // shares (docs/CLIPBOARD.md). Distinct from the browser's system
  // clipboard, which is gesture-gated; the washCopyText helper in
  // @wash/ui bridges the two where the browser allows.
  clipboardSetText(text: string): void;
  clipboardGetText(): Promise<string>;
  // clipboardPeek is the shell's cached copy, kept current by the
  // router's pushes: synchronous, for a paste handler that must decide
  // inside the event. Non-text content has empty text.
  clipboardPeek(): WashClipEntry;
  // clipboardGet fetches the full entry, bytes included (the pane's
  // image thumbnail).
  clipboardGet(): Promise<WashClipEntry & { data?: Uint8Array }>;
  onClipboardChanged(cb: (c: WashClipEntry) => void): () => void;
  // clipboardSaveImage writes a pasted image to a file on the router's
  // host, makes it the clipboard, and resolves its path (rejects when
  // the router couldn't write it).
  clipboardSaveImage(mime: string, bytes: Uint8Array): Promise<string>;
  // The selection slot: the last thing highlighted anywhere in wash,
  // pasted by middle-click. Never touches the system clipboard.
  selectionSetText(text: string): void;
  selectionPeek(): WashClipEntry;
  onSelectionChanged(cb: (c: WashClipEntry) => void): () => void;
}

// WashClipEntry is one slot's content as the shell knows it. source is the
// app it came from, at when it was set (unix ms, 0 = never), size the byte
// count of non-text content.
interface WashClipEntry {
  mime: string;
  text: string;
  size?: number;
  source?: string;
  at?: number;
}

interface Window {
  wash: WashGlobals;
}
