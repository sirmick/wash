// wash-app-imageview — a small single-image viewer. Left: a thumbnail list
// of the sibling images. Right: the selected image with wheel-zoom, drag-pan,
// fit/reset, and arrow-key prev/next. Image bytes and thumbnails stream from
// the BE over a raw channel via @wash/ui's createFileClient (no HTTP), so it
// works on the in-browser VM too.

import { Show, batch, createEffect, createSignal, onCleanup, onMount } from 'solid-js';
import type { Component, JSX } from 'solid-js';
import { ChevronLeft, ChevronRight, FolderOpen, Image as ImageIcon, ImagePlus, Maximize, ZoomIn, ZoomOut } from 'lucide-solid';
import { Button, FilePicker, VirtualGrid, createAppBus, createFileClient, defineWashApp, tokens } from '@wash/ui';
import type { FileClient } from '@wash/ui';
import { isThumbableName } from '@wash/fs-client';

const IV_TILE_H = 84; // fixed thumbnail-list tile height (px) for windowing

interface ImageItem {
  name: string;
  path: string;
}

const THUMB_DIM = 96;
const MIN_ZOOM = 0.1;
const MAX_ZOOM = 8;

// Picker filter: images first, then all files. The picker compiles the
// `re` source case-sensitively, so the All-files escape hatch covers
// uppercase extensions the regex would otherwise hide.
const IMAGE_FILTERS = [
  { label: 'Images', re: '\\.(jpe?g|png|gif|webp|bmp|svg|avif|ico|tiff?)$' },
  { label: 'All files', re: '' },
];

const App: Component<{ instance: string; host: HTMLElement; origin: string }> = (props) => {
  const [images, setImages] = createSignal<ImageItem[]>([]);
  const [index, setIndex] = createSignal(0);
  const [zoom, setZoom] = createSignal(1);
  const [pan, setPan] = createSignal({ x: 0, y: 0 });
  const [loadError, setLoadError] = createSignal('');
  const [mainUrl, setMainUrl] = createSignal<string | null>(null);
  // dir: the folder currently listed — tracks scan_ok so the Open dialog
  // starts where the user is. picker: the open dialog's mode, null = closed
  // ('open' = pick an image, 'directory' = pick a folder).
  const [dir, setDir] = createSignal('');
  const [picker, setPicker] = createSignal<'open' | 'directory' | null>(null);

  const fileClient: FileClient = createFileClient({ instance: props.instance, host: props.host, origin: props.origin });
  const current = (): ImageItem | null => images()[index()] ?? null;

  // pendingPath: the image path a persisted-state restore (or --open) wants
  // selected once the scan_ok for its folder lands. onState fires before any
  // scan_ok, so we stash the target here and consume it in handleBE.
  let pendingPath: string | null = null;

  const resetView = () => {
    setZoom(1);
    setPan({ x: 0, y: 0 });
  };
  const select = (i: number) => {
    if (i < 0 || i >= images().length) return;
    setIndex(i);
    resetView();
  };
  // Select by path so the windowed list (which renders item objects, not
  // indices) can drive selection without threading positions.
  const selectByPath = (p: string) => select(images().findIndex((im) => im.path === p));
  const step = (d: number) => {
    const n = images().length;
    if (n === 0) return;
    select((index() + d + n) % n);
  };
  const zoomBy = (factor: number) =>
    setZoom((z) => Math.min(MAX_ZOOM, Math.max(MIN_ZOOM, z * factor)));

  // Load the full-resolution bytes for the current image. Guarded so a
  // fast prev/next doesn't show a stale image when an earlier load lands late.
  createEffect(() => {
    const c = current();
    setLoadError('');
    if (!c) {
      setMainUrl(null);
      return;
    }
    let alive = true;
    setMainUrl(null);
    fileClient
      .url(c.path)
      .then((u) => alive && setMainUrl(u))
      .catch((err) => {
        if (alive) setLoadError(`Could not load ${c.name}. ${err instanceof Error ? err.message : ''}`);
      });
    onCleanup(() => {
      alive = false;
    });
  });

  // ---- pan (drag) ----
  let dragging = false;
  let lastX = 0;
  let lastY = 0;
  const onDown = (e: MouseEvent) => {
    dragging = true;
    lastX = e.clientX;
    lastY = e.clientY;
  };
  const onMove = (e: MouseEvent) => {
    if (!dragging) return;
    const dx = e.clientX - lastX;
    const dy = e.clientY - lastY;
    lastX = e.clientX;
    lastY = e.clientY;
    setPan((p) => ({ x: p.x + dx, y: p.y + dy }));
  };
  const onUp = () => {
    dragging = false;
  };
  const onWheel = (e: WheelEvent) => {
    e.preventDefault();
    zoomBy(e.deltaY < 0 ? 1.1 : 1 / 1.1);
  };

  const handleBE = (m: { kind?: string; dir?: string; images?: ImageItem[]; open?: string } | undefined) => {
    if (m?.kind !== 'scan_ok') return;
    const imgs = m.images ?? [];
    // A launch or picker selection wins over persisted state. Commit the
    // list and index together to avoid fetching an unrelated first image.
    const target = m.open || pendingPath;
    pendingPath = null;
    const idx = target ? imgs.findIndex((im) => im.path === target) : 0;
    batch(() => {
      if (m.dir) setDir(m.dir);
      setImages(imgs);
      setIndex(Math.max(0, idx));
      resetView();
    });
  };

  // onState fires on every (re)mount with the last persisted blob: stash the
  // desired image path and re-scan its folder; handleBE selects it on scan_ok.
  const onState = (state: unknown) => {
    const s = state as { dir?: string; path?: string } | null;
    if (!s || typeof s.dir !== 'string' || s.dir === '') {
      // A stateless mount uses the launch path, including on a fast reload.
      send({ kind: 'scan' });
      return;
    }
    pendingPath = typeof s.path === 'string' ? s.path : null;
    send({ kind: 'scan', dir: s.dir });
  };

  const { send, saveState } = createAppBus(props, { onMsg: handleBE, onState });

  // Persist {dir, path} whenever the listed folder or current image changes,
  // so a reconnect reopens on the same thing. Tiny blob; no zoom/pan.
  createEffect(() => {
    const d = dir();
    const c = current();
    if (!d) return;
    saveState({ dir: d, path: c?.path ?? '' });
  });

  onMount(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && (e.key === 'o' || e.key === 'O')) {
        e.preventDefault();
        // Ctrl+O → open an image; Ctrl+Shift+O → open a folder.
        setPicker(e.shiftKey ? 'directory' : 'open');
        return;
      }
      if (e.key === 'ArrowRight' || e.key === 'ArrowDown') {
        e.preventDefault();
        step(1);
      } else if (e.key === 'ArrowLeft' || e.key === 'ArrowUp') {
        e.preventDefault();
        step(-1);
      } else if (e.key === '+' || e.key === '=') {
        zoomBy(1.2);
      } else if (e.key === '-') {
        zoomBy(1 / 1.2);
      } else if (e.key === '0') {
        resetView();
      }
    };

    props.host.addEventListener('keydown', onKey);
    window.addEventListener('mousemove', onMove);
    window.addEventListener('mouseup', onUp);
    if (!props.host.hasAttribute('tabindex')) props.host.setAttribute('tabindex', '0');

    onCleanup(() => {
      props.host.removeEventListener('keydown', onKey);
      window.removeEventListener('mousemove', onMove);
      window.removeEventListener('mouseup', onUp);
      fileClient.dispose();
    });
  });

  return (
    <>
      <div style={leftColStyle}>
        <div style={listHeaderStyle}>
          <span style={listTitleStyle}>Images</span>
          <div style={{ flex: 1 }} />
          <Button
            variant="ghost"
            data-testid="iv-open-folder"
            title="Open folder… (Ctrl+Shift+O)"
            style={openBtnStyle}
            onClick={() => setPicker('directory')}
          >
            <FolderOpen size={15} />
          </Button>
          <Button
            variant="ghost"
            data-testid="iv-open-image"
            title="Open image… (Ctrl+O)"
            style={openBtnStyle}
            onClick={() => setPicker('open')}
          >
            <ImagePlus size={15} />
          </Button>
        </div>
        <Show
          when={images().length > 0}
          fallback={<div data-testid="iv-list" style={{ ...listStyle, padding: '16px', color: tokens.fgDim, 'font-size': tokens.fontSizeBase }}>No images</div>}
        >
        {/* Windowed: a 2000-image folder renders ~a few dozen tiles. */}
        <VirtualGrid
          data-testid="iv-list"
          items={images()}
          tileWidth={170}
          tileHeight={IV_TILE_H}
          gap={2}
          style={listStyle}
          renderItem={(img) => (
            <Thumb
              img={img}
              active={current()?.path === img.path}
              fileUrl={(p) => fileClient.url(p, { dim: THUMB_DIM })}
              onClick={() => selectByPath(img.path)}
            />
          )}
        />
        </Show>
      </div>

      <div data-testid="iv-main" style={mainStyle} onWheel={onWheel} onMouseDown={onDown}>
        <Show when={mainUrl()} fallback={
          <Show when={loadError()} fallback={<ImageIcon size={72} color={tokens.fgDim} />}>
            <span role="alert" style={{ color: tokens.fg }}>{loadError()}</span>
          </Show>
        }>
          <img
            data-testid="iv-image"
            src={mainUrl()!}
            onError={() => {
              setLoadError(`Could not decode ${current()?.name ?? 'image'}.`);
              setMainUrl(null);
            }}
            alt={current()?.name ?? ''}
            draggable={false}
            style={{
              transform: `translate(${pan().x}px, ${pan().y}px) scale(${zoom()})`,
              'max-width': '100%',
              'max-height': '100%',
              'object-fit': 'contain',
              cursor: 'grab',
              'user-select': 'none',
              'will-change': 'transform',
            }}
          />
        </Show>

        <div style={toolbarStyle}>
          <Button variant="icon" data-testid="iv-prev" title="Previous (←)" style={tbBtnStyle} onClick={() => step(-1)}>
            <ChevronLeft size={16} />
          </Button>
          <Button variant="icon" data-testid="iv-zoom-out" title="Zoom out (-)" style={tbBtnStyle} onClick={() => zoomBy(1 / 1.2)}>
            <ZoomOut size={16} />
          </Button>
          <Button variant="icon" data-testid="iv-fit" title="Fit / reset (0)" style={tbBtnStyle} onClick={resetView}>
            <Maximize size={16} />
          </Button>
          <Button variant="icon" data-testid="iv-zoom-in" title="Zoom in (+)" style={tbBtnStyle} onClick={() => zoomBy(1.2)}>
            <ZoomIn size={16} />
          </Button>
          <Button variant="icon" data-testid="iv-next" title="Next (→)" style={tbBtnStyle} onClick={() => step(1)}>
            <ChevronRight size={16} />
          </Button>
        </div>

        <Show when={current()}>
          <div data-testid="iv-caption" style={captionStyle}>
            {current()!.name} · {index() + 1}/{images().length} · {Math.round(zoom() * 100)}%
          </div>
        </Show>
      </div>

      {/* Open dialog: pick a folder (scan it) or a single image (scan its
          folder + select it). Confirm sends `scan {dir}`; the BE resolves a
          file vs folder. */}
      <FilePicker
        open={picker() !== null}
        mode={picker() ?? 'open'}
        host={props.host}
        hostInstanceID={props.instance}
        start={dir()}
        filters={IMAGE_FILTERS}
        onConfirm={(p) => {
          setPicker(null);
          send({ kind: 'scan', dir: p });
        }}
        onCancel={() => setPicker(null)}
        data-testid="iv-picker"
      />
    </>
  );
};

// Thumb lazily fetches its thumbnail when scrolled into view, falling back
// to an image glyph while loading / for non-thumbnailable formats.
const Thumb: Component<{
  img: ImageItem;
  active: boolean;
  fileUrl: (path: string) => Promise<string>;
  onClick: () => void;
}> = (props) => {
  const [url, setUrl] = createSignal<string | null>(null);
  let el: HTMLDivElement | undefined;
  onMount(() => {
    if (!isThumbableName(props.img.name) || !el) return;
    const io = new IntersectionObserver(
      (entries) => {
        for (const en of entries) {
          if (!en.isIntersecting) continue;
          io.disconnect();
          props.fileUrl(props.img.path).then(setUrl).catch(() => undefined);
        }
      },
      { rootMargin: '150px' },
    );
    io.observe(el);
    onCleanup(() => io.disconnect());
  });
  return (
    <div
      data-wash-hit
      ref={el}
      data-testid={`iv-thumb-${props.img.name}`}
      style={{ ...thumbStyle, background: props.active ? tokens.bgRowSelected : 'transparent' }}
      title={props.img.name}
      onClick={() => props.onClick()}
    >
      <div style={thumbBoxStyle}>
        <Show when={url()} fallback={<ImageIcon size={22} color={tokens.fgMuted} />}>
          <img src={url()!} alt="" style={{ 'max-width': '100%', 'max-height': '54px', 'object-fit': 'contain' }} />
        </Show>
      </div>
      <span style={thumbNameStyle}>{props.img.name}</span>
    </div>
  );
};

// ---- styles ----

// Left column: a fixed Open-toolbar header above the windowed list.
const leftColStyle: JSX.CSSProperties = {
  display: 'flex',
  'flex-direction': 'column',
  height: '100%',
  'min-height': 0,
  background: tokens.bgWindow,
  'border-right': `1px solid ${tokens.borderMenu}`,
  overflow: 'hidden',
};

const listHeaderStyle: JSX.CSSProperties = {
  display: 'flex',
  'align-items': 'center',
  gap: '4px',
  padding: '6px 8px',
  'border-bottom': `1px solid ${tokens.borderMenu}`,
  background: tokens.bgMenu,
  'flex-shrink': 0,
};

const listTitleStyle: JSX.CSSProperties = {
  'font-size': tokens.fontSizeSm,
  color: tokens.fgMuted,
  'font-weight': 600,
  'text-transform': 'uppercase',
  'letter-spacing': '0.04em',
};

// Sizing override layered onto <Button variant="ghost"> (which supplies the
// transparent fill, border, radius, color, cursor) to keep the compact 26×24
// icon footprint of the original open buttons.
const openBtnStyle: JSX.CSSProperties = {
  display: 'inline-flex',
  'align-items': 'center',
  'justify-content': 'center',
  width: '26px',
  height: '24px',
  padding: 0,
};

// Scroll-container chrome for the windowed list (VirtualGrid owns overflow).
const listStyle: JSX.CSSProperties = {
  flex: 1,
  'min-height': 0,
  background: tokens.bgWindow,
  'box-sizing': 'border-box',
};

const thumbStyle: JSX.CSSProperties = {
  display: 'flex',
  'flex-direction': 'column',
  'align-items': 'center',
  gap: '3px',
  padding: '6px 4px',
  cursor: 'pointer',
  'user-select': 'none',
  height: '100%',
  overflow: 'hidden',
  'box-sizing': 'border-box',
};

const thumbBoxStyle: JSX.CSSProperties = {
  width: '100%',
  height: '54px',
  display: 'flex',
  'align-items': 'center',
  'justify-content': 'center',
};

const thumbNameStyle: JSX.CSSProperties = {
  'font-size': '10px',
  color: tokens.fg,
  'max-width': '100%',
  overflow: 'hidden',
  'text-overflow': 'ellipsis',
  'white-space': 'nowrap',
};

const mainStyle: JSX.CSSProperties = {
  position: 'relative',
  display: 'flex',
  'align-items': 'center',
  'justify-content': 'center',
  overflow: 'hidden',
  background: tokens.bgCanvas,
};

const toolbarStyle: JSX.CSSProperties = {
  position: 'absolute',
  bottom: '12px',
  left: '50%',
  transform: 'translateX(-50%)',
  display: 'flex',
  gap: '4px',
  padding: '4px',
  background: tokens.bgMenu,
  border: `1px solid ${tokens.borderMenu}`,
  'border-radius': `${tokens.radiusLg}px`,
  'box-shadow': tokens.shadowMenu,
};

// Sizing override layered onto <Button variant="icon"> (transparent, no border,
// centered) to keep the 30×28 toolbar footprint and medium radius.
const tbBtnStyle: JSX.CSSProperties = {
  width: '30px',
  height: '28px',
  'border-radius': `${tokens.radiusMd}`,
  padding: 0,
};

const captionStyle: JSX.CSSProperties = {
  position: 'absolute',
  top: '8px',
  left: '50%',
  transform: 'translateX(-50%)',
  'font-size': tokens.fontSizeSm,
  color: tokens.fgMuted,
  background: tokens.bgMenu,
  padding: '2px 10px',
  'border-radius': `${tokens.radiusMd}px`,
  'max-width': '80%',
  overflow: 'hidden',
  'text-overflow': 'ellipsis',
  'white-space': 'nowrap',
};

defineWashApp('wash-app-imageview', (props) => <App {...props} />, {
  style: `display:grid;grid-template-columns:180px 1fr;width:100%;height:100%;background:${tokens.bgCanvas};color:${tokens.fg};box-sizing:border-box;overflow:hidden`,
});
