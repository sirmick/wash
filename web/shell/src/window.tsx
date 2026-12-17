// Floating window component. Mounts the app's custom element in a
// shadow-DOM-free slot (the element itself owns Shadow DOM); the
// frame owns titlebar, drag, focus-raise, and close.
//
// Geometry, focus, and state come from the WM store, which mirrors
// router state. Pointer interactions emit window.move / window.resize
// / window.focus / window.state on the wire; the router applies them
// and broadcasts a session.patch back, which lands in the store.

import { For, Show, createEffect, createSignal, onCleanup, onMount, type JSX } from 'solid-js';
import { TextDialog, accentColor, tokens, Menu, MenuItem, MenuSeparator } from '@wash/ui';
import { registerMountedElement, unregisterMountedElement } from './api';
import { tagFor, compoundInstanceId, LOCAL_ORIGIN, type Origin } from './clients';
import { hostColor } from './host-colors';
import {
  cellLayout,
  floatInLayout,
  floatWindowAt,
  hasFreeSlot,
  moveWindowToSlot,
  setDragHover,
  slotOf,
  tileInLayout,
  windowTiling,
} from './tiling-runtime';
import { frameToWin, slotAt, slotFrames } from './tiling';
import { PanelPicker } from './layout-menu';
import { resizeRect, sendToViewportRect, viewportForRect, type ResizeEdge } from './viewport-math.ts';
import {
  VIEWPORTS_PER_AXIS,
  CrashInfo,
  desktop,
  cellWorkArea,
  viewport,
  isFocused,
  moveLocal,
  raiseLocal,
  resizeLocal,
  screenSize,
  setViewport,
  viewportFor,
  Win,
} from './wm';
import { AlertOctagon, Copy, Maximize2, Minimize2, Minus, X } from 'lucide-solid';
import { systemCopyTextChecked, washAssetUrl } from '@wash/ui';

// originHost is the short host shown after a remote window's title ("Editor
// @ai"): the part after "user@", or the whole origin if it's a bare host/IP.
// Empty for LOCAL windows — they get no suffix.
function originHost(origin: Origin): string {
  if (origin === LOCAL_ORIGIN) return '';
  const at = origin.lastIndexOf('@');
  return at >= 0 ? origin.slice(at + 1) : origin;
}

export interface WindowProps {
  win: Win;
  onClose: (win: Win) => void;
}

export function FloatingWindow(props: WindowProps) {
  let slot!: HTMLDivElement;

  // Local "drag override" so the visible position tracks the cursor
  // at 60Hz without round-tripping every frame. On pointer-up we
  // send window.move once; the store catches up via the broadcast
  // patch a moment later and we clear the override.
  const [dragX, setDragX] = createSignal<number | null>(null);
  const [dragY, setDragY] = createSignal<number | null>(null);
  // Same idea for resize. A left or top edge moves the origin too, so a
  // resize carries its own position override (resizeX/Y) — separate from
  // dragX/Y, whose presence is what fades a window being moved.
  const [resizeW, setResizeW] = createSignal<number | null>(null);
  const [resizeH, setResizeH] = createSignal<number | null>(null);
  const [resizeX, setResizeX] = createSignal<number | null>(null);
  const [resizeY, setResizeY] = createSignal<number | null>(null);
  // The titlebar's own context menu, at viewport coords (what Menu wants).
  // taskbar: opened from the window's taskbar pill (openWindowMenu), which
  // adds Move to 0,0 and Quit and must sit above the taskbar's layer.
  const [rename, setRename] = createSignal<{ session: string; instance: string; title: string }>();
  const [titleMenu, setTitleMenu] = createSignal<{ x: number; y: number; taskbar?: boolean } | null>(null);
  const tiling = () => windowTiling(props.win);
  createEffect(() => {
    const req = windowMenuRequest();
    if (!req || req.windowID !== props.win.windowID || req.origin !== props.win.origin) return;
    setWindowMenuRequest(null);
    setTitleMenu({ x: req.x, y: req.y, taskbar: true });
  });

  onMount(() => {
    // Don't mount the (dead) custom element when the BE has already
    // crashed by the time we get a chance to render — the crash
    // tombstone owns the slot. props.win.crashed can also flip true
    // later, after the element is already mounted; the slot just
    // sits behind the absolute-positioned overlay in that case.
    if (props.win.crashed) {
      window.wash.focusWindow(props.win.windowID, props.win.origin);
      return;
    }
    // tagFor returns the per-origin mangled tag for a remote window (so it
    // instantiates the bundle the remote router served, not a same-named
    // local element); the manifest tag unchanged for local windows.
    const el = document.createElement(tagFor(props.win.origin, props.win.element));
    // The app-facing instance id is origin-tagged so window.wash routes the
    // app's messages back to the owning router; local ids stay unprefixed.
    const cid = compoundInstanceId(props.win.origin, props.win.instanceID);
    el.setAttribute('data-wash-instance', cid);
    // The window's origin (LOCAL or a remote host) — defineWashApp reads it
    // into props.origin so the app routes its raw channels to the right
    // host's connection (docs/REMOTE.md §4).
    el.setAttribute('data-wash-origin', props.win.origin);
    // window_id lets per-window shell built-ins (the <wash-app-display>
    // video decoder) find their video channel via the display-window
    // registry. Backward-compatible: existing app elements ignore it.
    el.setAttribute('data-wash-window', String(props.win.windowID));
    slot.appendChild(el);
    // Defer registerMountedElement to a microtask so the custom
    // element's Solid onMount has run and any `wash:state` /
    // `wash:msg` listeners are wired BEFORE registerMountedElement
    // dispatches them. Without this, apps that set up their
    // listeners inside onMount (e.g. wash-fm) miss the wash:state
    // event entirely and never initialize their FE state.
    queueMicrotask(() => registerMountedElement(cid, el));
    window.wash.focusWindow(props.win.windowID, props.win.origin);
  });
  onCleanup(() => {
    unregisterMountedElement(compoundInstanceId(props.win.origin, props.win.instanceID));
  });

  const onTitlebarPointerDown = (ev: PointerEvent) => {
    // Left button only. This ran for any button, so a right-press started a
    // drag and captured the pointer: the window faded as if being moved
    // while the context menu opened over it, and the preventDefault below
    // suppressed the gesture the menu is for.
    if (ev.button !== 0) return;
    ev.preventDefault();
    window.wash.focusWindow(props.win.windowID, props.win.origin);
    const startX = ev.clientX;
    const startY = ev.clientY;
    const origX = props.win.x;
    const origY = props.win.y;
    const target = ev.currentTarget as HTMLElement;
    target.setPointerCapture(ev.pointerId);
    const onMove = (m: PointerEvent) => {
      // Clamp drag to the virtual-desktop plane (VIEWPORTS_PER_AXIS²
      // cells). Windows that escape would still be reachable via the
      // pager, but a window with its titlebar dragged past the right
      // edge of cell (2,*) would be orphaned for everyone without a
      // pager open. Clamping keeps the titlebar grabbable.
      const s = screenSize();
      const maxX = s.w * VIEWPORTS_PER_AXIS - props.win.w;
      const maxY = s.h * VIEWPORTS_PER_AXIS - props.win.h;
      const rawX = origX + (m.clientX - startX);
      const rawY = origY + (m.clientY - startY);
      setDragX(Math.round(Math.max(0, Math.min(maxX, rawX))));
      setDragY(Math.round(Math.max(0, Math.min(maxY, rawY))));
      // Over a tiled cell, the panel under the pointer is where a drop
      // lands (WM_LAYOUT §7). Shift drops it floating instead.
      setDragHover(m.shiftKey ? null : panelUnder(m.clientX, m.clientY));
    };
    const onUp = (u: PointerEvent) => {
      target.removeEventListener('pointermove', onMove);
      target.removeEventListener('pointerup', onUp);
      target.releasePointerCapture(ev.pointerId);
      const x = dragX();
      const y = dragY();
      const hover = u.shiftKey ? null : panelUnder(u.clientX, u.clientY);
      setDragHover(null);
      if (x != null && y != null && hover) {
        // Dropped on a panel: the window goes straight to that panel's
        // frame, not to where the pointer left it. A tall window dropped
        // low would otherwise have its centre — and so its cell — below
        // the panel it was dropped on, and tiling would let it go.
        moveWindowToSlot(props.win, hover.cell, hover.slot);
        const l = cellLayout(hover.cell);
        const frame = l ? slotFrames(l.shape, cellWorkArea(hover.cell.vx, hover.cell.vy))[hover.slot] : undefined;
        if (frame) {
          const g = frameToWin(frame, props.win.chromeless);
          moveLocal(props.win.origin, props.win.windowID, g.x, g.y);
          window.wash.moveWindow(props.win.windowID, g.x, g.y, props.win.origin);
          resizeLocal(props.win.origin, props.win.windowID, g.w, g.h);
          window.wash.resizeWindow(props.win.windowID, g.w, g.h, props.win.origin);
        }
        setDragX(null);
        setDragY(null);
        return;
      }
      if (x != null && y != null && u.shiftKey) {
        const vp = viewport();
        const s = screenSize();
        const dropCell = viewportForRect({ x: u.clientX + vp.vx * s.w, y: u.clientY + vp.vy * s.h, w: 0, h: 0 }, s, VIEWPORTS_PER_AXIS);
        floatWindowAt(props.win, dropCell, x, y);
      }
      if (x != null && y != null && (x !== origX || y !== origY)) {
        // Optimistic: commit to the store BEFORE clearing the
        // override so frameStyle reads the new position the next
        // frame, not the stale props.win.x while waiting for the
        // router's session.patch to land.
        moveLocal(props.win.origin, props.win.windowID, x, y);
        window.wash.moveWindow(props.win.windowID, x, y, props.win.origin);
      }
      setDragX(null);
      setDragY(null);
    };
    target.addEventListener('pointermove', onMove);
    target.addEventListener('pointerup', onUp);
  };

  // panelUnder is the tiled panel under a screen point, if any: the cell
  // the point is in, and the slot whose frame holds it.
  const panelUnder = (clientX: number, clientY: number): { cell: { vx: number; vy: number }; slot: number } | null => {
    const vp = viewport();
    const s = screenSize();
    const p = { x: clientX + vp.vx * s.w, y: clientY + vp.vy * s.h };
    const cell = viewportForRect({ ...p, w: 0, h: 0 }, s, VIEWPORTS_PER_AXIS);
    const l = cellLayout(cell);
    if (!l || l.shape === '') return null;
    const slot = slotAt(l.shape, cellWorkArea(cell.vx, cell.vy), p);
    return slot < 0 ? null : { cell, slot };
  };

  const onWindowPointerDown = () => window.wash.focusWindow(props.win.windowID, props.win.origin);

  // Pointer events don't fire during an HTML5 drag, so a drag from
  // one window's row to another window never raises the target.
  // Hook dragenter (fires once when the drag crosses into the frame)
  // to raise the window under the cursor so the user can see the
  // drop target. focusWindow is idempotent — re-entering an already-
  // focused window is a no-op.
  const onWindowDragEnter = () => window.wash.focusWindow(props.win.windowID, props.win.origin);

  // Resize from any edge or corner: track the override locally, commit on
  // release. edge names which sides move — 'se' is the classic grip; a
  // side on the left or top moves the origin as the size changes, so the
  // opposite edge stays put.
  const onResizeHandlePointerDown = (edge: ResizeEdge) => (ev: PointerEvent) => {
    if (ev.button !== 0) return;
    ev.preventDefault();
    ev.stopPropagation();
    window.wash.focusWindow(props.win.windowID, props.win.origin);
    const target = ev.currentTarget as HTMLElement;
    target.setPointerCapture(ev.pointerId);
    const startX = ev.clientX;
    const startY = ev.clientY;
    const origX = props.win.x;
    const origY = props.win.y;
    const origW = props.win.w;
    const origH = props.win.h;
    // Stream the resize to the BE live during the drag, throttled to one
    // in-flight animation frame, so the guest app reconfigures and repaints
    // continuously instead of only snapping once on release. Without this
    // the canvas just CSS-scales the last frame mid-drag ("janky / only
    // sometimes re-renders") and the guest never sees intermediate sizes.
    let rafPending: number | null = null;
    const flush = () => {
      rafPending = null;
      const w = resizeW();
      const h = resizeH();
      if (w != null && h != null) window.wash.resizeWindow(props.win.windowID, w, h, props.win.origin);
    };
    const onMove = (m: PointerEvent) => {
      const g = resizeRect({ x: origX, y: origY, w: origW, h: origH }, edge, m.clientX - startX, m.clientY - startY);
      setResizeW(g.w);
      setResizeH(g.h);
      if (g.x !== origX) setResizeX(g.x);
      if (g.y !== origY) setResizeY(g.y);
      if (rafPending == null) rafPending = requestAnimationFrame(flush);
    };
    const onUp = () => {
      target.removeEventListener('pointermove', onMove);
      target.removeEventListener('pointerup', onUp);
      target.releasePointerCapture(ev.pointerId);
      if (rafPending != null) {
        cancelAnimationFrame(rafPending);
        rafPending = null;
      }
      const w = resizeW();
      const h = resizeH();
      const x = resizeX() ?? origX;
      const y = resizeY() ?? origY;
      // Position first: a left/top resize is a move plus a resize, and
      // committing the size alone would grow the window the wrong way
      // until the move landed.
      if (x !== origX || y !== origY) {
        moveLocal(props.win.origin, props.win.windowID, x, y);
        window.wash.moveWindow(props.win.windowID, x, y, props.win.origin);
      }
      if (w != null && h != null && (w !== origW || h !== origH)) {
        resizeLocal(props.win.origin, props.win.windowID, w, h);
        window.wash.resizeWindow(props.win.windowID, w, h, props.win.origin);
      }
      setResizeW(null);
      setResizeH(null);
      setResizeX(null);
      setResizeY(null);
    };
    target.addEventListener('pointermove', onMove);
    target.addEventListener('pointerup', onUp);
  };

  // Frame geometry depends on state. Maximized = the work area of the
  // window's home cell (cellWorkArea: the screen less taskbar and sidebar).
  // Window chrome: the stored window w/h is the CONTENT (slot) size — what
  // the app element / guest surface actually gets. The frame adds a fixed-
  // height titlebar + a 1px border per side. TITLEBAR_H MUST equal the
  // wash-titlebar element's height below, or the slot won't equal the stored
  // size and a guest surface (wash-app-display) will clip by the difference.
  const TITLEBAR_H = 28;
  const FRAME_BORDER = 1;

  const frameStyle = () => {
    // Chromeless windows (e.g. wash-washamp's Webamp) drop the frame
    // entirely: no titlebar, no border, transparent background — the
    // guest surface paints its own chrome edge-to-edge. We keep the
    // drop shadow so the floating window still reads as separate from
    // the desktop behind it.
    const chromeless = !!props.win.chromeless;
    // Per-side border colors so a pack can paint a raised 3D bevel
    // (light top/left, dark bottom/right — the NT look). Both default
    // to the focus-aware flat color, so non-bevel packs look unchanged.
    const fb = isFocused(props.win) ? tokens.borderFocus : tokens.borderWindow;
    const base = {
      position: 'absolute' as const,
      background: chromeless ? 'transparent' : tokens.bgWindow,
      'border-style': chromeless ? ('none' as const) : ('solid' as const),
      'border-width': '1px',
      'border-top-color': `var(--wash-border-light, ${fb})`,
      'border-left-color': `var(--wash-border-light, ${fb})`,
      'border-bottom-color': `var(--wash-border-dark, ${fb})`,
      'border-right-color': `var(--wash-border-dark, ${fb})`,
      // Drop shadow by default; a pack can prepend inset edges here to
      // paint a raised 3D bevel *inside* the frame (NT does), which
      // reads regardless of the wallpaper behind the window.
      'box-shadow': 'var(--wash-window-shadow, 0 6px 24px rgba(0,0,0,0.4))',
      display: 'flex',
      'flex-direction': 'column' as const,
      color: tokens.fg,
      'box-sizing': 'border-box' as const,
      // Render from the FE's global stacking value (gz), not the router's
      // per-router z: the latter collides across origins, so a focused remote
      // window would otherwise sink behind local windows. See wm.ts Win.gz.
      'z-index': props.win.gz,
      // Re-enable pointer events inside the viewport cam container,
      // which sets pointer-events:none so clicks in empty space fall
      // through to the desktop surface (taskbar, wallpaper).
      'pointer-events': 'auto' as const,
    };
    if (props.win.state === 'minimized') {
      return { ...base, display: 'none' };
    }
    if (props.win.state === 'maximized') {
      // The frame lives inside the viewport cam container, which is
      // translated by (-vx*W, -vy*H). A static left:0/top:0 only lines
      // up with the visible screen on cell (0,0); on any other cell the
      // window flies off toward the (0,0) corner. Anchor instead to the
      // window's home-viewport origin in plane coords so that, after the
      // cam translate, the frame lands flush at the screen's top-left.
      //
      // cellWorkArea is reactive in the screen size (so the frame snaps
      // to the screen edges on a browser resize and stays aligned with the
      // cam, which pans by the same size) and in the sidebar's
      // reservation (so the titlebar controls never sit under it).
      const vp = viewportFor(props.win);
      const a = cellWorkArea(vp.vx, vp.vy);
      return {
        ...base,
        left: `${a.x}px`,
        top: `${a.y}px`,
        width: `${a.w}px`,
        height: `${a.h}px`,
      };
    }
    const x = dragX() ?? resizeX() ?? props.win.x;
    const y = dragY() ?? resizeY() ?? props.win.y;
    const w = resizeW() ?? props.win.w;
    const h = resizeH() ?? props.win.h;
    // Fade the frame slightly while dragging so the user can see
    // what's behind the window without releasing the pointer —
    // useful when dragging into a viewport boundary to gauge how
    // far you've moved.
    const dragging = dragX() !== null;
    // w/h is CONTENT (slot) size; a chromed frame adds a fixed titlebar +
    // 1px border per side, so the slot equals the stored size exactly —
    // guest surfaces fill it with no titlebar-height clip, and geometry
    // feedback can't shrink-spiral. A chromeless frame adds neither, so
    // the frame IS the content box.
    const bd = chromeless ? 0 : FRAME_BORDER;
    const tb = chromeless ? 0 : TITLEBAR_H;
    return {
      ...base,
      left: `${x}px`,
      top: `${y}px`,
      width: `${w + bd * 2}px`,
      height: `${h + tb + bd * 2}px`,
      opacity: dragging ? 0.72 : 1,
    };
  };

  // sendToViewport moves the window onto cell (vx, vy). There is no
  // per-window viewport to set: every window lives in one plane of
  // VIEWPORTS_PER_AXIS² screens and the shell pans a camera over it
  // (wm.ts), so "send to a viewport" is a plain move by whole screens.
  // The same clamp as the drag path keeps it on the plane, and
  // window.wash.moveWindow (not a raw sendCtrl) is what marks the
  // geometry pending so an in-flight patch cannot snap it back.
  const sendToViewport = (vx: number, vy: number) => {
    const { x, y } = sendToViewportRect(props.win, screenSize(), VIEWPORTS_PER_AXIS, vx, vy);
    if (x === props.win.x && y === props.win.y) return;
    moveLocal(props.win.origin, props.win.windowID, x, y);
    window.wash.moveWindow(props.win.windowID, x, y, props.win.origin);
  };

  // moveHome is the taskbar's rescue for a window that has gone missing:
  // back to the plane's origin, at a size that fits one screen, and the
  // camera brought to it. Restored first — a maximized or minimized window
  // ignores moves (wmstate.go) — and sized from what is actually free: the
  // home cell's work area less the frame's own chrome.
  const moveHome = () => {
    const id = props.win.windowID;
    const o = props.win.origin;
    if (props.win.state !== 'normal') window.wash.restoreWindow(id, o);
    const a = cellWorkArea(0, 0);
    const margin = 16;
    const maxW = Math.max(160, a.w - FRAME_BORDER * 2 - margin);
    const maxH = Math.max(80, a.h - TITLEBAR_H - FRAME_BORDER * 2 - margin);
    const w = Math.min(props.win.w, maxW);
    const h = Math.min(props.win.h, maxH);
    moveLocal(o, id, 0, 0);
    window.wash.moveWindow(id, 0, 0, o);
    if (w !== props.win.w || h !== props.win.h) {
      resizeLocal(o, id, w, h);
      window.wash.resizeWindow(id, w, h, o);
    }
    setViewport(0, 0);
    window.wash.focusWindow(id, o);
  };

  // The plane's cells, in pager reading order, with the one this window is
  // currently on marked. Recomputed per open so a window dragged between
  // cells shows the right one disabled.
  const viewportCells = () => {
    const cur = viewportFor(props.win);
    const out: { vx: number; vy: number; n: number; current: boolean }[] = [];
    for (let vy = 0; vy < VIEWPORTS_PER_AXIS; vy++) {
      for (let vx = 0; vx < VIEWPORTS_PER_AXIS; vx++) {
        out.push({ vx, vy, n: vy * VIEWPORTS_PER_AXIS + vx + 1, current: vx === cur.vx && vy === cur.vy });
      }
    }
    return out;
  };

  // Right-click the titlebar: window actions, and which viewport it sits on.
  // The window is focused first so the menu acts on what the user just
  // pointed at, matching every other right-click surface.
  const onTitlebarContextMenu = (ev: MouseEvent) => {
    ev.preventDefault();
    ev.stopPropagation();
    window.wash.focusWindow(props.win.windowID, props.win.origin);
    setTitleMenu({ x: ev.clientX, y: ev.clientY });
  };

  // Double-click the titlebar toggles maximize ↔ normal.
  const onTitlebarDblClick = () => {
    if (props.win.state === 'maximized') {
      window.wash.restoreWindow(props.win.windowID, props.win.origin);
    } else {
      window.wash.maximizeWindow(props.win.windowID, props.win.origin);
    }
  };

  // Titlebar background tracks focus, EXCEPT for windows whose backing
  // process is uid 0 (or one of the privilege-chain reserved ids): a
  // dark red stripe identifies the privilege scope at a glance, and
  // the value comes from router-attested SessionWindow.is_root — apps
  // cannot self-declare it. The non-focused tone mixes the red toward
  // the window surface (darker on dark packs, paler on light ones) so
  // focus is still distinguishable. A crashed window's titlebar
  // is a brighter red regardless of focus — the tombstone state needs
  // to be unmistakable.
  const titlebarBackground = () => {
    if (props.win.crashed) return tokens.borderDanger;
    if (props.win.isRoot) {
      return isFocused(props.win) ? tokens.bgDanger : `color-mix(in srgb, ${tokens.bgDanger} 70%, ${tokens.bgWindow})`;
    }
    // Titlebar bg via override vars (default to the pack's selected/menu
    // surfaces) so NT can paint a navy active / gray inactive caption.
    return isFocused(props.win)
      ? `var(--wash-titlebar-active, ${tokens.bgRowSelected})`
      : `var(--wash-titlebar-inactive, ${tokens.bgMenu})`;
  };

  // Outlines without dedicated color art inherit the pack's accent.
  // Root windows keep a neutral outline alongside the red
  // privilege stripe (which already carries the identity signal).
  // A pack with a colored caption (Lisbon's cobalt) sets
  // --wash-titlebar-icon, since an accent hue can vanish into it.
  const titlebarIconColor = () => {
    if (props.win.isRoot) return undefined;
    return `var(--wash-titlebar-icon, ${accentColor(props.win.element || props.win.instanceID, props.win.accent)})`;
  };
  // Root and crashed captions paint the pack's danger tones, which are
  // chosen to carry the pack's ordinary fg — not a caption fg picked for
  // a colored titlebar (white on Lisbon's cobalt would vanish on its pale
  // danger pink). The buttons inherit this.
  const titlebarForeground = () =>
    props.win.crashed || props.win.isRoot ? tokens.fg : `var(--wash-titlebar-fg, ${tokens.fg})`;

  return (
    <div
      class="wash-window"
      classList={{ 'wash-window-root': !!props.win.isRoot }}
      data-is-root={props.win.isRoot ? 'true' : undefined}
      onPointerDown={onWindowPointerDown}
      onDragEnter={onWindowDragEnter}
      style={frameStyle()}
    >
      {/* Per-host colour marker: identifies which remote host a window
          belongs to. Null (no marker) for LOCAL windows, so "no marker"
          means "this machine". For chromed windows it's a band of diagonal
          stripes in the host hue sitting in the middle of the titlebar; for
          chromeless windows (no titlebar) it falls back to a thin top line
          above the guest surface. */}
      <Show when={hostColor(props.win.origin)}>
        {(c) =>
          props.win.chromeless ? (
            <div
              data-testid="wash-host-stripe"
              data-origin={props.win.origin}
              style={{
                position: 'absolute',
                top: '0',
                left: '0',
                right: '0',
                height: '3px',
                background: c(),
                'z-index': 3,
                'pointer-events': 'none',
              }}
            />
          ) : (
            <div
              data-testid="wash-host-stripe"
              data-origin={props.win.origin}
              style={{
                position: 'absolute',
                top: '0',
                left: '50%',
                transform: 'translateX(-50%)',
                height: `${TITLEBAR_H}px`,
                width: '64px',
                // A few diagonal slashes in the host hue, centred over the
                // titlebar. The 16px period gives ~four visible stripes
                // across the band; the gradient is masked to fade the edges
                // so it reads as a marker, not a hard-edged block.
                'background-image': `repeating-linear-gradient(-45deg, ${c()} 0 3px, transparent 3px 13px)`,
                '-webkit-mask-image':
                  'linear-gradient(90deg, transparent, #000 30%, #000 70%, transparent)',
                'mask-image':
                  'linear-gradient(90deg, transparent, #000 30%, #000 70%, transparent)',
                opacity: 0.9,
                'z-index': 3,
                'pointer-events': 'none',
              }}
            />
          )
        }
      </Show>
      <Show when={!props.win.chromeless}>
      <div
        class="wash-titlebar"
        onPointerDown={onTitlebarPointerDown}
        onContextMenu={onTitlebarContextMenu}
        onDblClick={onTitlebarDblClick}
        style={{
          display: 'flex',
          'align-items': 'center',
          height: `${TITLEBAR_H}px`,
          'box-sizing': 'border-box',
          padding: '0 8px',
          background: titlebarBackground(),
          color: titlebarForeground(),
          cursor: 'move',
          'user-select': 'none',
          // Window title uses the title type style (Chicago in Copland, etc.).
          font: tokens.type.titleSm,
        }}
      >
        {props.win.icon && (
          <svg
            data-testid="window-icon"
            data-icon={props.win.icon}
            width="13"
            height="13"
            fill="none"
            stroke="currentColor"
            stroke-width="2"
            stroke-linecap="round"
            stroke-linejoin="round"
            style={{
              'flex-shrink': 0,
              'margin-right': '6px',
              opacity: 0.85,
              color: titlebarIconColor(),
            }}
            aria-hidden="true"
          >
            <use href={washAssetUrl(`icons.svg#${props.win.isRoot ? '' : 'app-'}${props.win.icon}`)} />
          </svg>
        )}
        <span style={{ flex: 1, overflow: 'hidden', 'text-overflow': 'ellipsis', 'white-space': 'nowrap' }}>
          {props.win.title}
          <Show when={originHost(props.win.origin)}>
            {(host) => <span style={{ opacity: 0.6, 'margin-left': '6px' }}>@{host()}</span>}
          </Show>
        </span>
        <button
          data-wash-hit
          onPointerDown={(e) => e.stopPropagation()}
          onClick={(e) => {
            e.stopPropagation();
            window.wash.minimizeWindow(props.win.windowID, props.win.origin);
          }}
          data-testid="window-minimize"
          aria-label="Minimize window"
          style={titlebarBtnStyle}
        >
          <Minus size={14} />
        </button>
        <button
          data-wash-hit
          onPointerDown={(e) => e.stopPropagation()}
          onClick={(e) => {
            e.stopPropagation();
            if (props.win.state === 'maximized') {
              window.wash.restoreWindow(props.win.windowID, props.win.origin);
            } else {
              window.wash.maximizeWindow(props.win.windowID, props.win.origin);
            }
          }}
          data-testid="window-maximize"
          aria-label={props.win.state === 'maximized' ? 'Restore window' : 'Maximize window'}
          style={titlebarBtnStyle}
        >
          {props.win.state === 'maximized' ? <Minimize2 size={12} /> : <Maximize2 size={12} />}
        </button>
        <button
          data-wash-hit
          // Stop pointerdown from bubbling so the titlebar's drag
          // handler does not capture the pointer and swallow the click.
          onPointerDown={(e) => e.stopPropagation()}
          onClick={(e) => {
            e.stopPropagation();
            props.onClose(props.win);
          }}
          data-testid="window-close"
          style={titlebarBtnStyle}
          aria-label="Close window"
        >
          <X size={14} />
        </button>
      </div>
      </Show>
      <Show when={rename()} keyed>{r =>
        <TextDialog label="Taskbar title" value={r.title} maxLength={48}
          hint="Clear the title to restore automatic naming."
          cancel={() => setRename(undefined)}
          submit={pin => {
            window.wash.sendAppMsg(r.session, { kind: 'commander_pin', instance: r.instance, pin });
            setRename(undefined);
          }} />
      }</Show>
      <Show when={titleMenu()}>
        {(m) => (
          <Menu
            x={m().x}
            y={m().y}
            onDismiss={() => setTitleMenu(null)}
            data-testid="window-context-menu"
            zIndex={m().taskbar ? TASKBAR_MENU_Z : undefined}
          >
            <MenuItem
              label={props.win.state === 'maximized' ? 'Restore' : 'Maximize'}
              data-testid="window-ctx-maximize"
              onClick={() => {
                setTitleMenu(null);
                onTitlebarDblClick();
              }}
            />
            <MenuItem
              label="Minimize"
              data-testid="window-ctx-minimize"
              onClick={() => {
                setTitleMenu(null);
                window.wash.minimizeWindow(props.win.windowID, props.win.origin);
              }}
            />
            {/* In a cell with a layout: take the window out of its panel,
                or put a floating one into the first free panel. */}
            <Show when={tiling() !== 'none'}>
              <MenuSeparator />
              <PanelPicker
                win={props.win}
                onPick={(c, j) => {
                  setTitleMenu(null);
                  moveWindowToSlot(props.win, c, j);
                }}
              />
              <Show when={tiling() === 'slotted' && slotOf(props.win) > 0}>
                <MenuItem
                  label="Swap with main"
                  title="Swap places with the window in the first panel"
                  data-testid="window-ctx-swap-main"
                  onClick={() => {
                    setTitleMenu(null);
                    moveWindowToSlot(props.win, viewportFor(props.win), 0);
                  }}
                />
              </Show>
              <Show
                when={tiling() === 'slotted'}
                fallback={
                  <MenuItem
                    label="Tile"
                    title="Put this window in the layout's first free panel"
                    disabled={!hasFreeSlot(viewportFor(props.win))}
                    data-testid="window-ctx-tile"
                    onClick={() => {
                      setTitleMenu(null);
                      tileInLayout(props.win);
                    }}
                  />
                }
              >
                <MenuItem
                  label="Float"
                  title="Take this window out of the layout"
                  data-testid="window-ctx-float"
                  onClick={() => {
                    setTitleMenu(null);
                    floatInLayout(props.win);
                  }}
                />
              </Show>
            </Show>
            <MenuSeparator />
            {/* One row per cell of the VIEWPORTS_PER_AXIS² plane, numbered
                the way the pager reads (left to right, top to bottom). The
                cell the window is already on is disabled rather than hidden,
                so the list does not reshuffle as windows move. */}
            <For each={viewportCells()}>
              {(c) => (
                <MenuItem
                  label={`Send to viewport ${c.n}`}
                  title={`Row ${c.vy + 1}, column ${c.vx + 1}`}
                  disabled={c.current}
                  data-testid={`window-ctx-send-${c.vx}-${c.vy}`}
                  onClick={() => {
                    setTitleMenu(null);
                    sendToViewport(c.vx, c.vy);
                  }}
                />
              )}
            </For>
            <Show when={m().taskbar && props.win.origin === LOCAL_ORIGIN && !props.win.isRoot &&
              window.wash.hostgwState().get(LOCAL_ORIGIN)?.has('commander')}>
              <MenuItem
                label="Rename taskbar entry…"
                data-testid="window-ctx-name"
                onClick={() => {
                  setTitleMenu(null);
                  const d = desktop();
                  if (!d) return;
                  const instance = props.win.instanceID;
                  const current = window.wash.windows().find(w => w.instanceID === instance);
                  setRename({session:d.instanceID, instance, title:current?.taskTitle || props.win.title});
                }}
              />
            </Show>
            <Show when={m().taskbar}>
              <MenuSeparator />
              <MenuItem
                label="Move to 0,0"
                title="Back to the top-left of the desktop, resized to fit one screen"
                data-testid="window-ctx-home"
                onClick={() => {
                  setTitleMenu(null);
                  moveHome();
                }}
              />
            </Show>
            <MenuSeparator />
            <MenuItem
              label="Close"
              data-testid="window-ctx-close"
              onClick={() => {
                setTitleMenu(null);
                props.onClose(props.win);
              }}
            />
            <Show when={m().taskbar}>
              <MenuItem
                label="Quit"
                title="End the app now, without asking it first — unsaved work is lost"
                data-testid="window-ctx-quit"
                onClick={() => {
                  setTitleMenu(null);
                  window.wash.quitWindow(props.win.windowID, props.win.origin);
                }}
              />
            </Show>
          </Menu>
        )}
      </Show>
      <div ref={slot} style={{ flex: 1, overflow: props.win.chromeless ? 'visible' : 'auto', position: 'relative' }}>
        <Show when={props.win.crashed}>
          <CrashPane info={props.win.crashed!} title={props.win.title} />
        </Show>
      </div>
      {/* Bottom-right resize grip. Rendered for chromeless windows too (M8b)
          — a CSD guest's own resize edge lives in the shadow margin we crop
          away, so it's unreachable; this wash-owned grip drives window.resize
          (→ the guest's set_size) instead. Invisible for chromeless so it
          doesn't clutter the guest's own chrome; just the resize cursor. */}
      {/* The other seven edges and corners: invisible strips along each
          side, a little wider at the corners. Not on a maximized window,
          which has no edges to move (the router drops its resizes). */}
      {/* Not on a tiled window either: its size is its panel's, and the
          dividers between panels are what resize it. */}
      <Show when={props.win.state !== 'maximized' && tiling() !== 'slotted'}>
        <For each={EDGE_HANDLES}>
          {(hd) => (
            <div
              data-testid={`window-resize-${hd.edge}`}
              onPointerDown={onResizeHandlePointerDown(hd.edge)}
              style={{ position: 'absolute', 'z-index': '1', cursor: hd.cursor, ...hd.box }}
            />
          )}
        </For>
      </Show>
      <Show when={tiling() !== 'slotted'}>
      <div
        class="wash-resize-handle"
        data-testid="window-resize"
        onPointerDown={onResizeHandlePointerDown('se')}
        title="Resize"
        style={{
          position: 'absolute',
          right: '0',
          bottom: '0',
          width: props.win.chromeless ? '18px' : '14px',
          height: props.win.chromeless ? '18px' : '14px',
          cursor: 'nwse-resize',
          'z-index': '1',
          background: props.win.chromeless
            ? 'transparent'
            : 'linear-gradient(135deg, transparent 50%, rgba(255,255,255,0.18) 50%, rgba(255,255,255,0.18) 70%, transparent 70%)',
        }}
      />
      </Show>
    </div>
  );
}

// The seven handles beyond the bottom-right grip. EDGE px thick along each
// side, CORNER px square at the corners (drawn after the sides, so a
// corner wins where they overlap). Inset from the titlebar's buttons: the
// top-right corner is small enough to leave the close button its target.
const EDGE = 5;
const CORNER = 10;
const EDGE_HANDLES: { edge: ResizeEdge; cursor: string; box: JSX.CSSProperties }[] = [
  { edge: 'n', cursor: 'ns-resize', box: { top: `-${EDGE / 2}px`, left: `${CORNER}px`, right: `${CORNER}px`, height: `${EDGE}px` } },
  { edge: 's', cursor: 'ns-resize', box: { bottom: `-${EDGE / 2}px`, left: `${CORNER}px`, right: `${CORNER}px`, height: `${EDGE}px` } },
  { edge: 'w', cursor: 'ew-resize', box: { left: `-${EDGE / 2}px`, top: `${CORNER}px`, bottom: `${CORNER}px`, width: `${EDGE}px` } },
  { edge: 'e', cursor: 'ew-resize', box: { right: `-${EDGE / 2}px`, top: `${CORNER}px`, bottom: `${CORNER}px`, width: `${EDGE}px` } },
  { edge: 'nw', cursor: 'nwse-resize', box: { top: `-${EDGE / 2}px`, left: `-${EDGE / 2}px`, width: `${CORNER}px`, height: `${CORNER}px` } },
  { edge: 'ne', cursor: 'nesw-resize', box: { top: `-${EDGE / 2}px`, right: `-${EDGE / 2}px`, width: `${CORNER / 2 + 1}px`, height: `${CORNER / 2 + 1}px` } },
  { edge: 'sw', cursor: 'nesw-resize', box: { bottom: `-${EDGE / 2}px`, left: `-${EDGE / 2}px`, width: `${CORNER}px`, height: `${CORNER}px` } },
];

// openWindowMenu opens a window's own context menu from outside it — the
// taskbar pill's right-click (window.wash.openWindowMenu). The window
// renders it, so the two menus cannot drift; the request only says where,
// and marks it as the taskbar's (Move to 0,0 and Quit on top).
const [windowMenuRequest, setWindowMenuRequest] = createSignal<{ origin: Origin; windowID: number; x: number; y: number } | null>(null);
export function openWindowMenu(origin: Origin, windowID: number, x: number, y: number): void {
  setWindowMenuRequest({ origin, windowID, x, y });
}

// Above the session app's taskbar layer (z-index 10000), which a menu
// opened from it would otherwise sit under.
const TASKBAR_MENU_Z = 10001;

// Re-exported for the desktop button click path, which raises a
// window before invoking a wire helper.
export { raiseLocal };

// CrashPane renders the in-place tombstone for a window whose BE
// process exited abnormally. Replaces the (dead) custom element with
// a red-headed banner + scrollable log + Copy button. The window's
// close button still works (FE-only removal from the WM store).
function CrashPane(props: { info: CrashInfo; title: string }) {
  const [copied, setCopied] = createSignal(false);
  const summary = () => {
    const parts = [`exit ${props.info.exitCode}`];
    if (props.info.signal) parts.push(`signal ${props.info.signal}`);
    if (props.info.uptime) parts.push(`ran ${props.info.uptime}`);
    return parts.join(' • ');
  };
  const onCopy = async () => {
    // Wash clipboard first — that write can't fail and makes the log
    // pasteable into a wash terminal even where the system write is
    // blocked (insecure context, no permission); the system copy's
    // real verdict drives the "copied" feedback.
    window.wash.clipboardSetText(props.info.log);
    if (await systemCopyTextChecked(props.info.log)) {
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1_500);
    }
  };
  return (
    <div
      data-testid="window-crashed"
      style={{
        position: 'absolute',
        inset: '0',
        background: `color-mix(in srgb, ${tokens.bgDanger} 55%, ${tokens.bgWindow})`,
        color: tokens.fgDanger,
        display: 'flex',
        'flex-direction': 'column',
        'box-sizing': 'border-box',
        font: tokens.type.monoMd,
      }}
    >
      <div
        style={{
          display: 'flex',
          'align-items': 'center',
          gap: '8px',
          padding: '10px 12px',
          background: tokens.bgDanger,
          'border-bottom': `1px solid ${tokens.borderDanger}`,
          color: tokens.fgDanger,
          font: tokens.type.textMd,
        }}
      >
        <AlertOctagon size={16} />
        <div style={{ flex: 1 }}>
          <div style={{ 'font-weight': '600' }}>{props.title} crashed</div>
          <div style={{ opacity: '0.75', 'font-size': tokens.fontSizeSm }}>
            {props.info.appID} — {summary()}
          </div>
        </div>
        <button
          data-wash-hit
          type="button"
          onClick={onCopy}
          data-testid="window-crashed-copy"
          aria-label="Copy crash log"
          title="Copy log to clipboard"
          style={{
            display: 'flex',
            'align-items': 'center',
            gap: '4px',
            background: copied() ? tokens.bgSuccess : tokens.bgDanger,
            color: tokens.fg,
            border: `1px solid ${tokens.borderDanger}`,
            'border-radius': tokens.radiusSm,
            padding: '4px 8px',
            cursor: 'pointer',
            font: 'inherit',
            'font-size': tokens.fontSizeMd,
          }}
        >
          <Copy size={12} />
          {copied() ? 'copied' : 'copy'}
        </button>
      </div>
      <textarea
        data-testid="window-crashed-log"
        readonly
        spellcheck={false}
        value={props.info.log || '(no output captured)'}
        style={{
          flex: 1,
          margin: '0',
          padding: '10px 12px',
          background: `color-mix(in srgb, ${tokens.bgDanger} 40%, ${tokens.bgInset})`,
          color: tokens.fgDanger,
          border: 'none',
          outline: 'none',
          resize: 'none',
          'font-family': 'inherit',
          'font-size': tokens.fontSizeMd,
          'line-height': '1.45',
          'white-space': 'pre',
          'overflow': 'auto',
        }}
      />
    </div>
  );
}

// A flex box, not inline text: an inline SVG sits on the text baseline, which
// left the glyphs a pixel or two off the titlebar's vertical centre.
const titlebarBtnStyle = {
  background: 'transparent',
  color: 'inherit',
  border: 'none',
  cursor: 'pointer',
  padding: '0 8px',
  height: '22px',
  display: 'inline-flex',
  'align-items': 'center',
  'justify-content': 'center',
  'line-height': 0,
  'flex-shrink': 0,
};
