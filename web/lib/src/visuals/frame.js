// Only the parent holds the other end of this port. Source arrives as data,
// never as part of the frame's HTML or script.
export function renderer(draw) {
  window.onmessage = async ({ source, ports, data }) => {
    if (source !== parent || !ports.length) return;
    window.onmessage = null;
    const port = ports[0];
    try {
      const result = await draw(data);
      if (typeof result === 'string') {
        port.postMessage({ svg: result });
      } else {
        port.postMessage({ width: result.clientWidth, height: result.clientHeight });
        port.onmessage = () => result.toBlob((blob) => port.postMessage({ blob }));
      }
    } catch {
      port.postMessage({ error: true });
    }
  };
}
