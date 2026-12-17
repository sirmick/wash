// Shell-host API exposed to mounted app elements as `window.wash`.
// Apps inside custom elements use this to listen to chrome state
// (catalog, open windows) and to request actions (spawn via app_msg,
// focus, close).

import { type Origin, parseInstanceId, compoundInstanceId, compoundChannelId } from './clients.ts';
import { type WireBytes } from './wire.ts';

export interface CatalogApp {
  id: string;
  name: string;
  icon?: string;
  /** Brand color (CSS color) for the launcher icon. Falls back to a
   * deterministic hash of `id` when unset, so no row stays mono. */
  accent?: string;
  // Same vocabulary the wire documents (wire.ShellCatalogApp) and the
  // public API declares (WashCatalogApp). Widened to string here, the
  // shell's own catalog type was not assignable to the one it hands apps.
  surface: 'window' | 'desktop';
  instancing: 'multi' | 'single' | 'singleton';
  disabled?: boolean;
  reason?: string;
}

// PanelDesc is one app-supplied settings panel from the catalog's
// `panels` list (wire.ShellPanelDesc, passed through verbatim so field
// names match the wire JSON). The settings app renders a section per
// descriptor and calls window.wash.loadSettingsPanel(app_id) to define
// + mount the element on demand.
export interface PanelDesc {
  app_id: string;
  section: string;
  element: string;
  icon?: string;
  order?: number;
}

export interface WindowInfo {
  isRoot?: boolean;
  /** Origin (router) the window belongs to; LOCAL for the shell's own. */
  origin: Origin;
  windowID: number;
  taskTitle?: string;
  instanceID: string;
  appID: string;
  element: string;
  icon?: string;
  title: string;
  focused: boolean;
  /** The owning app asked for the human; cleared by the router on focus. */
  attention: boolean;
  state: 'normal' | 'minimized' | 'maximized';
  // Global (3W×3H plane) coords and dimensions. The pager renders
  // window outlines from these; the rest of the chrome ignores them.
  x: number;
  y: number;
  w: number;
  h: number;
  // viewport cell that owns this window (derived from center). The
  // taskbar pill uses this for dblclick snap-to-viewport.
  viewport: { vx: number; vy: number };
}

export type Listener<T> = (v: T) => void;

// Sub is a tiny pub/sub holding the current value plus a set of
// listeners. `on` fires the listener immediately with the current
// value so subscribers don't need a separate "get".
export class Sub<T> {
  private current: T;
  private listeners = new Set<Listener<T>>();

  constructor(initial: T) {
    this.current = initial;
  }

  get value(): T {
    return this.current;
  }

  set(v: T): void {
    this.current = v;
    for (const l of this.listeners) l(v);
  }

  on(cb: Listener<T>): () => void {
    this.listeners.add(cb);
    cb(this.current);
    return () => {
      this.listeners.delete(cb);
    };
  }
}

// mountedElements tracks the live custom element for each declared
// instance id. registerMountedElement is called from Desktop /
// FloatingWindow once an element is in the DOM; deliverToInstance
// queues messages that arrive before the element mounts so nothing is
// dropped during the race between addWindow and Solid's onMount.
const mountedElements = new Map<string, HTMLElement>();
const pendingMessages = new Map<string, unknown[]>();

// Latest saved FE-state blob per instance. Delivered to the element
// as a `wash:state` CustomEvent on (re)mount. Updated by router's
// session.snapshot / session.patch deliveries.
const savedStates = new Map<string, unknown>();
export function savedStateFor(id: string): unknown {
  return savedStates.get(id);
}

export interface ResolvedWindowContent {
  source: 'app' | 'backing-store' | 'none';
  content?: unknown;
  error?: string;
}

/** Resolve an app's explicit Content API, falling back to saved app_state. */
export function resolveWindowContent(instanceID: string): ResolvedWindowContent {
  const el = mountedElements.get(instanceID) as (HTMLElement & { washContent?: () => unknown }) | undefined;
  if (el?.washContent) {
    try {
      const content = el.washContent();
      if (content !== undefined) return { source: 'app', content };
    } catch (err) {
      const error = err instanceof Error ? err.message : String(err);
      if (savedStates.has(instanceID)) {
        return { source: 'backing-store', content: savedStates.get(instanceID), error };
      }
      return { source: 'none', error };
    }
  }
  if (savedStates.has(instanceID)) {
    return { source: 'backing-store', content: savedStates.get(instanceID) };
  }
  return { source: 'none' };
}

// rawSubscribers maps an ORIGIN-SCOPED channel key → callback for
// incoming raw bytes. Keyed by compoundChannelId(origin, channel) so a
// remote host's channel 5 never collides with a local app's channel 5
// (docs/REMOTE.md §4 — per-origin app wiring). Elements register via
// window.wash.openRawChannelFor; the per-client WS dispatch routes
// matching frames through with that client's origin.
type RawSubscriber = (bytes: WireBytes, replay: boolean) => void;
const rawSubscribers = new Map<string, RawSubscriber>();
// A resync announces one snapshot frame. Remember it even before the
// terminal mounts (page reload), scoped just like the raw subscription.
const replaySizes = new Map<string, number>();
// pendingRaw queues bytes that arrive on a channel before any
// subscriber registers (the BE typically writes its first byte the
// moment the router binds the channel, ahead of the BE → FE
// app_msg that tells the FE the channel id). Same origin-scoped key.
const pendingRaw = new Map<string, { bytes: WireBytes; replay: boolean }[]>();
// pendingRawBytes mirrors pendingRaw's per-channel byte total so the cap
// check is O(1) per push instead of re-summing the queue.
const pendingRawBytes = new Map<string, number>();

// PENDING_RAW_CAP_BYTES bounds bytes parked for a channel that never gets a
// subscriber — e.g. an app whose bundle failed to import (element never
// mounts → no subscribeRaw) while its BE keeps streaming. Without a cap the
// queue grows for as long as the BE writes (REVIEW-DATAPATH F7). Drop-oldest:
// a torn tail is more useful than an OOM, and a Bulk stream that overflows
// here is also going "behind" router-side, which resyncs from the ring on
// subscribe.
const PENDING_RAW_CAP_BYTES = 1 << 20; // 1 MiB per channel

/** mountedElement is the app element for an (origin-tagged) instance id,
 *  or undefined before it mounts / after it unmounts. */
export function mountedElement(instanceID: string): HTMLElement | undefined {
  return mountedElements.get(instanceID);
}

export function registerMountedElement(instanceID: string, el: HTMLElement): void {
  mountedElements.set(instanceID, el);
  // Deliver the latest saved state first — apps initialize by listening
  // for wash:state, so it must arrive before any subsequent wash:msg.
  // null means "no prior state": apps should treat it as first launch.
  const state = savedStates.has(instanceID) ? savedStates.get(instanceID) : null;
  el.dispatchEvent(new CustomEvent('wash:state', { detail: state, bubbles: false }));

  const q = pendingMessages.get(instanceID);
  if (q) {
    pendingMessages.delete(instanceID);
    for (const data of q) {
      el.dispatchEvent(new CustomEvent('wash:msg', { detail: data, bubbles: false }));
    }
  }
}

// setSavedState updates the cached blob for an instance. We do NOT
// dispatch wash:state to a live element — that would echo the app's
// own writes back to itself (the BE save → router patch → setSavedState
// chain runs on every persist) and trigger a feedback loop. wash:state
// fires only on (re)mount via registerMountedElement.
//
// Tradeoff: a second browser tab viewing the same session sees
// app-state changes only on its next refresh, not in realtime. Worth
// it for the much simpler single-writer story.
export function setSavedState(instanceID: string, state: unknown): void {
  if (state == null) {
    savedStates.delete(instanceID);
  } else {
    savedStates.set(instanceID, state);
  }
}

// clearSavedState drops the cached blob (instance destroyed).
export function clearSavedState(instanceID: string): void {
  savedStates.delete(instanceID);
}

// replaceSavedStates replaces the entire cache. Used on snapshot
// processing to drop any stale entries from instances the router no
// longer knows about.
export function replaceSavedStates(origin: Origin, states: Record<string, unknown> | undefined): void {
  // app_state from a session.snapshot is keyed by BARE instance id and is
  // authoritative only for the router it came from. Drop this origin's
  // existing (compound-keyed) entries, then set the new ones compound —
  // other origins' saved states are untouched.
  for (const k of [...savedStates.keys()]) {
    if (parseInstanceId(k).origin === origin) savedStates.delete(k);
  }
  if (states) {
    for (const [bare, v] of Object.entries(states)) {
      if (v != null) savedStates.set(compoundInstanceId(origin, bare), v);
    }
  }
}

// announceReconnect tells every element of origin that is STILL mounted
// that its connection came back: a `wash:reconnected` CustomEvent. (Not
// the raw-channel resync below — that is one channel's bytes falling
// behind; this is the whole connection having been away.)
//
// A WS blip does not remount anything — the snapshot that follows it
// upserts the windows that survived in place — so "pull on mount"
// (ARCHITECTURE.md, Reconnect & durability) never runs for them, and any
// BE push the router dropped while no shell was attached stays lost. An
// app whose view is fed by pushes re-asks on this the way it asks on
// mount. Elements that mount after this call get wash:state instead.
export function announceReconnect(origin: Origin): void {
  for (const [id, el] of mountedElements) {
    if (parseInstanceId(id).origin !== origin) continue;
    el.dispatchEvent(new CustomEvent('wash:reconnected', { bubbles: false }));
  }
}

export function unregisterMountedElement(instanceID: string): void {
  mountedElements.delete(instanceID);
  pendingMessages.delete(instanceID);
}

export function deliverToInstance(instanceID: string, data: unknown): void {
  const el = mountedElements.get(instanceID);
  if (el) {
    el.dispatchEvent(new CustomEvent('wash:msg', { detail: data, bubbles: false }));
    return;
  }
  let q = pendingMessages.get(instanceID);
  if (!q) {
    q = [];
    pendingMessages.set(instanceID, q);
  }
  q.push(data);
}

// Raw channel API exposed via window.wash.openRawChannel /
// writeRaw. v0.1 uses one-callback-per-channel; if a future need
// arises we can move to a small EventTarget per channel.

// deliverRaw routes bytes to the channel's subscriber, or parks them (capped)
// if none has registered yet. Returns true when a subscriber CONSUMED the
// bytes — the caller grants router credit only then (never for parked bytes),
// so a channel that never gets a subscriber can't keep the router streaming
// into an unbounded queue (REVIEW-DATAPATH F7).
export function deliverRaw(origin: Origin, channelID: number, bytes: WireBytes): boolean {
  const key = compoundChannelId(origin, channelID);
  const size = replaySizes.get(key);
  if (size !== undefined) replaySizes.delete(key);
  const replay = size === bytes.length;
  const cb = rawSubscribers.get(key);
  if (cb) {
    cb(bytes, replay);
    return true;
  }
  let q = pendingRaw.get(key);
  if (!q) {
    q = [];
    pendingRaw.set(key, q);
  }
  q.push({ bytes, replay });
  let total = (pendingRawBytes.get(key) ?? 0) + bytes.length;
  if (total > PENDING_RAW_CAP_BYTES) {
    let dropped = 0;
    while (q.length > 1 && total > PENDING_RAW_CAP_BYTES) {
      const old = q.shift()!.bytes;
      total -= old.length;
      dropped += old.length;
    }
    console.warn(`wash: pendingRaw channel ${channelID} over ${PENDING_RAW_CAP_BYTES}B cap — dropped ${dropped}B oldest (no subscriber)`);
  }
  pendingRawBytes.set(key, total);
  return false;
}

export function subscribeRaw(origin: Origin, channelID: number, cb: RawSubscriber): () => void {
  const key = compoundChannelId(origin, channelID);
  rawSubscribers.set(key, cb);
  const q = pendingRaw.get(key);
  if (q) {
    pendingRaw.delete(key);
    pendingRawBytes.delete(key);
    for (const { bytes, replay } of q) cb(bytes, replay);
  }
  return () => {
    if (rawSubscribers.get(key) === cb) {
      rawSubscribers.delete(key);
    }
  };
}

export function closeRawSubscriber(origin: Origin, channelID: number): void {
  const key = compoundChannelId(origin, channelID);
  rawSubscribers.delete(key);
  replaySizes.delete(key);
  pendingRaw.delete(key);
  pendingRawBytes.delete(key);
  const onUnbind = unbindSubscribers.get(key);
  if (onUnbind) {
    unbindSubscribers.delete(key);
    try {
      onUnbind();
    } catch (e) {
      console.error('wash: unbind subscriber:', e);
    }
  }
}

// unbindSubscribers: origin-scoped channel key → callback run when the router
// unbinds the channel (channel.unbind). A raw consumer whose teardown rides
// in-band (a display popup overlay's {close:true} control frame, Bulk class
// and credit-gated) can't rely on that frame arriving before — or at all
// once — the channel is gone: the Interactive unbind overtakes the Bulk lane.
// The unbind itself is the authoritative "this channel is over" signal.
const unbindSubscribers = new Map<string, () => void>();

export function subscribeUnbind(origin: Origin, channelID: number, cb: () => void): () => void {
  const key = compoundChannelId(origin, channelID);
  unbindSubscribers.set(key, cb);
  return () => {
    if (unbindSubscribers.get(key) === cb) unbindSubscribers.delete(key);
  };
}

// resyncSubscribers maps an origin-scoped channel key → a callback that
// resets the channel's terminal before a replay. The router sends a
// channel.resync (docs/PTY_ROBUST.md, Fix B) when a terminal that went
// "behind" can deliver again: live output was suppressed to avoid a torn
// stream, and a clean reset + realigned snapshot now restores it. The
// callback runs synchronously, BEFORE the snapshot bytes that follow on
// the raw channel (same WS message order), so the snapshot renders into a
// reset terminal. A fresh terminal needs no reset, but its queued raw
// frame still carries the replay flag so old probes stay silent.
const resyncSubscribers = new Map<string, () => void>();

export function subscribeResync(origin: Origin, channelID: number, cb: () => void): () => void {
  const key = compoundChannelId(origin, channelID);
  resyncSubscribers.set(key, cb);
  return () => {
    if (resyncSubscribers.get(key) === cb) {
      resyncSubscribers.delete(key);
    }
  };
}

export function deliverResync(origin: Origin, channelID: number, replayBytes = 0): void {
  const key = compoundChannelId(origin, channelID);
  if (replayBytes > 0) replaySizes.set(key, replayBytes);
  else replaySizes.delete(key);
  resyncSubscribers.get(key)?.();
}

// ---- Display window ↔ video channel registry ----
//
// The built-in <wash-app-display> element (wash-app-display.ts) renders
// one window's video stream. wash-display windows carry element
// "wash-app-display" with an empty app bundle, so the element is a shell
// built-in keyed by WINDOW id (not instance id — a single background
// wash-display instance owns many display windows).
//
// The router announces a window's video channel via channel.bind with
// kind="video" {channel_id, window_id}. main.tsx forwards that here as
// bindVideoChannel(window_id, channel_id). The element registers itself
// on mount via registerDisplayWindow(window_id, el). Either order works:
//   - bind before mount → channel id is stashed; replayed on register.
//   - mount before bind → element waits; attached when the bind lands.
// This mirrors the pendingMessages / pendingRaw pattern above.
//
// Actual frame bytes still flow through deliverRaw(channel_id, …); the
// element subscribes via subscribeRaw(channel_id) once attached.

interface DisplayElement extends HTMLElement {
  attachVideoChannel(channelID: number): void;
  // Optional: a child-surface (menu/dropdown) overlay channel for this
  // window. Implemented by <wash-app-display>; see DISPLAY.md §12 (M3).
  attachPopupChannel?(channelID: number): void;
}

// Window ids are per-router, so a remote display window can share an id with
// a local one. Key the registries by (origin, windowID) — same reason raw
// channels use compoundChannelId — so a remote wash-display window never
// clobbers a local one's element/channel (docs/REMOTE.md R2). Reuses the
// channel codec (origin + int → unique string); parseInstanceId reverses it.
function winKey(origin: Origin, windowID: number): string {
  return compoundChannelId(origin, windowID);
}

const displayWindows = new Map<string, DisplayElement>();
const videoChannelForWindow = new Map<string, number>();
// Popup channels that arrived before the parent element registered, per
// (origin, window).
const pendingPopupChannels = new Map<string, number[]>();

export function registerDisplayWindow(origin: Origin, windowID: number, el: DisplayElement): void {
  const key = winKey(origin, windowID);
  displayWindows.set(key, el);
  const ch = videoChannelForWindow.get(key);
  if (ch !== undefined) {
    try {
      el.attachVideoChannel(ch);
    } catch (e) {
      console.error('wash: attachVideoChannel (register):', e);
    }
  }
  const pops = pendingPopupChannels.get(key);
  if (pops && el.attachPopupChannel) {
    pendingPopupChannels.delete(key);
    for (const c of pops) {
      try {
        el.attachPopupChannel(c);
      } catch (e) {
        console.error('wash: attachPopupChannel (register):', e);
      }
    }
  }
}

export function unregisterDisplayWindow(origin: Origin, windowID: number, el: DisplayElement): void {
  // Only drop if the registered element is still us — guards against a
  // remount that already re-registered before our disconnect ran.
  const key = winKey(origin, windowID);
  if (displayWindows.get(key) === el) {
    displayWindows.delete(key);
  }
}

// bindVideoChannel records (and, if the element is mounted, attaches)
// the video channel for a window. Called from main.tsx's channel.bind
// handler when kind === wire.ChannelKindVideo ("video"), scoped to the
// origin of the router that bound it.
export function bindVideoChannel(origin: Origin, windowID: number, channelID: number): void {
  const key = winKey(origin, windowID);
  videoChannelForWindow.set(key, channelID);
  const el = displayWindows.get(key);
  if (el) {
    try {
      el.attachVideoChannel(channelID);
    } catch (e) {
      console.error('wash: attachVideoChannel (bind):', e);
    }
  }
}

// bindPopupChannel routes a child-surface (menu/dropdown) overlay channel
// to the PARENT window's display element. Called from main.tsx's
// channel.bind handler when kind === "video-popup". Origin-scoped like the
// video registry (window ids are per-router). If the element isn't mounted
// yet, the channel is stashed and replayed on register.
export function bindPopupChannel(origin: Origin, parentWindowID: number, channelID: number): void {
  const key = winKey(origin, parentWindowID);
  const el = displayWindows.get(key);
  if (el && el.attachPopupChannel) {
    try {
      el.attachPopupChannel(channelID);
    } catch (e) {
      console.error('wash: attachPopupChannel (bind):', e);
    }
    return;
  }
  const list = pendingPopupChannels.get(key) ?? [];
  list.push(channelID);
  pendingPopupChannels.set(key, list);
}

// forgetVideoChannel clears the stashed video channel for a window of this
// origin. Called on channel.unbind so a later rebind on the same window id
// doesn't replay a dead channel to a freshly-mounted element. Scoped to the
// origin so an unbind on B can't drop a local window's identical channel id.
export function forgetVideoChannel(origin: Origin, channelID: number): void {
  for (const [key, chID] of videoChannelForWindow) {
    if (chID === channelID && parseInstanceId(key).origin === origin) {
      videoChannelForWindow.delete(key);
      break;
    }
  }
}
