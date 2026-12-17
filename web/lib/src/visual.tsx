import { createSignal, onCleanup, onMount, Show, type Component, type JSX } from 'solid-js';
import { Check, CodeXml, Copy, Download, Eye, Maximize2, Minimize2, Minus, Plus, Scan } from 'lucide-solid';
import { Button } from './button';
import { washCopyText } from './clipboard';
import { saveDownload } from './save-download';
import { tokens } from './tokens';

export const formats = ['mermaid', 'plantuml', 'vega-lite'];

export const Visual: Component<{ lang: string; code: string; children: JSX.Element }> = (p) => {
  let frame!: HTMLIFrameElement;
  let panel!: HTMLDivElement;
  let viewport!: HTMLDivElement;
  let image!: HTMLImageElement;
  const [url, setUrl] = createSignal('');
  const [size, setSize] = createSignal({ w: 0, h: 0 });
  const [copied, setCopied] = createSignal(false);
  const [error, setError] = createSignal(false);
  const [source, setSource] = createSignal(false);
  const [large, setLarge] = createSignal(false);
  const [width, setWidth] = createSignal(0);
  const [zoom, setZoom] = createSignal(1);
  const scale = () =>
    !size().w
      ? 1
      : Math.min(1, width() / size().w, (large() ? window.innerHeight * 0.8 : 440) / size().h) * zoom();
  const chart = p.lang === 'vega-lite';
  const { port1, port2 } = new MessageChannel();
  const fail = () => setError(true);
  let reset: ReturnType<typeof setTimeout>;
  function copy() {
    washCopyText(p.code);
    setCopied(true);
    clearTimeout(reset);
    reset = setTimeout(() => setCopied(false), 1200);
  }
  const download = async (blob: Blob | null) => {
    if (blob?.type === 'image/png')
      saveDownload(p.lang + '.png', [new Uint8Array(await blob.arrayBuffer())], 'visual-download');
  };
  function exportPNG() {
    if (chart) return port1.postMessage('png');
    const canvas = document.createElement('canvas');
    const ratio = Math.min(2, 4096 / Math.max(size().w, size().h));
    canvas.width = size().w * ratio;
    canvas.height = size().h * ratio;
    const ctx = canvas.getContext('2d')!;
    ctx.fillStyle = 'white';
    ctx.fillRect(0, 0, canvas.width, canvas.height);
    ctx.drawImage(image, 0, 0, canvas.width, canvas.height);
    canvas.toBlob(download);
  }
  function expand() {
    if (large()) panel.hidePopover();
    else panel.showPopover();
  }
  onMount(() => {
    const observer = new ResizeObserver(() => setWidth(viewport.clientWidth));
    observer.observe(viewport);
    panel.ontoggle = () => {
      setLarge(panel.matches(':popover-open'));
      setZoom(1);
    };
    const abort = new AbortController();
    const timer = setTimeout(fail, 15000);
    onCleanup(() => {
      observer.disconnect();
      clearTimeout(reset);
      abort.abort();
      clearTimeout(timer);
      port1.close();
      port2.close();
      if (url()) URL.revokeObjectURL(url());
    });
    port1.onmessage = ({ data }) => {
      clearTimeout(timer);
      if (data.blob instanceof Blob) void download(data.blob);
      else if (!chart && typeof data.svg === 'string') {
        setUrl(URL.createObjectURL(new Blob([data.svg], { type: 'image/svg+xml' })));
      } else if (chart && data.width > 0 && data.height > 0) {
        setSize({ w: data.width, h: data.height });
      } else fail();
    };
    // The only script is our bundled engine. The opaque frame cannot read
    // Wash's DOM or storage, connect to a server or follow external includes.
    if (p.code.length > 50000) return fail();
    fetch('/vendor/visual-' + p.lang + '.js', { signal: abort.signal })
      .then((r) => {
        if (!r.ok) throw Error();
        return r.text();
      })
      .then((js) => {
        if (abort.signal.aborted) return;
        frame.onload = () => {
          frame.onload = null;
          frame.contentWindow?.postMessage(p.code, '*', [port2]);
        };
        const nonce = crypto.getRandomValues(new Uint32Array(4)).join('');
        frame.srcdoc = `<!doctype html><meta http-equiv="Content-Security-Policy" content="default-src 'none'; script-src 'nonce-${nonce}'; style-src 'unsafe-inline'; img-src data: blob:; base-uri 'none'"><body style="margin:0;overflow:hidden"><script nonce="${nonce}">${js.replace(/<\/script/gi, '<\\/script')}</script>`;
      })
      .catch(fail);
  });
  const action = (label: string, icon: JSX.Element, fn: () => void) => (
    <Button size="sm" variant="icon" title={label} aria-label={label} onClick={fn}>
      {icon}
    </Button>
  );
  return (
    <div
      ref={panel}
      popover="auto"
      style={{
        display: 'block',
        position: large() ? 'fixed' : 'relative',
        inset: large() ? '0' : 'auto',
        margin: large() ? 'auto' : '0',
        width: large() ? '94vw' : '100%',
        height: large() ? '92vh' : 'auto',
        padding: '6px',
        'box-sizing': 'border-box',
        background: tokens.bgInset,
        color: tokens.fg,
        border: '1px solid ' + tokens.borderMenu,
        'border-radius': tokens.radiusSm,
        overflow: 'auto',
      }}
    >
      <div
        style={{
          display: 'flex',
          gap: '6px',
          'flex-wrap': 'wrap',
          'align-items': 'center',
          'margin-bottom': '5px',
          font: tokens.type.monoSm,
        }}
      >
        {p.lang}
        <Show when={!error()}>
          {action(source() ? 'Preview' : 'Source', source() ? <Eye size={15}/> : <CodeXml size={15}/>, () => setSource(!source()))}
          <Show when={size().w && !source()}>
            {action(copied() ? 'Copied' : 'Copy source', copied() ? <Check size={15}/> : <Copy size={15}/>, copy)}
            {action('Download PNG', <Download size={15}/>, exportPNG)}
            {action('Zoom out', <Minus size={15}/>, () => setZoom(Math.max(0.25, zoom() / 1.4)))}
            {action('Fit', <Scan size={15}/>, () => setZoom(1))}
            {action('Zoom in', <Plus size={15}/>, () => setZoom(Math.min(32, zoom() * 1.4)))}
          </Show>
        </Show>
        {action(large() ? 'Close' : 'Expand', large() ? <Minimize2 size={15}/> : <Maximize2 size={15}/>, expand)}
      </div>
      <Show when={error()}>Couldn’t render this block. Check syntax and size.</Show>
      <Show when={source() || error()}>{p.children}</Show>
      <div
        ref={viewport}
        style={{
          display: source() || error() ? 'none' : 'block',
          overflow: 'auto',
          'max-height': large() ? '82vh' : '440px',
          background: 'white',
          color: 'black',
        }}
        onPointerDown={(e) => {
          if (e.button === 0) viewport.setPointerCapture(e.pointerId);
        }}
        onPointerMove={(e) => {
          if (viewport.hasPointerCapture(e.pointerId)) viewport.scrollBy(-e.movementX, -e.movementY);
        }}
      >
        <Show when={!size().w}>Rendering…</Show>
        <div
          style={{
            position: 'relative',
            margin: 'auto',
            overflow: 'hidden',
            width: size().w * scale() + 'px',
            height: size().h * scale() + 'px',
          }}
        >
          <Show when={!error() && !url()}>
            <iframe
              ref={frame}
              title={p.lang}
              sandbox="allow-scripts"
              style={{
                border: '0',
                display: 'block',
                width: (size().w || 800) + 'px',
                height: (size().h || 600) + 'px',
                transform: 'scale(' + scale() + ')',
                'transform-origin': 'top left',
              }}
            />
          </Show>
          <Show when={url()}>
            <img
              ref={image}
              src={url()}
              alt={p.lang + ' diagram'}
              draggable={false}
              style={{ display: 'block', width: '100%', height: '100%' }}
              onLoad={() => setSize({ w: image.naturalWidth, h: image.naturalHeight })}
              onError={fail}
            />
          </Show>
        </div>
      </div>
    </div>
  );
};
