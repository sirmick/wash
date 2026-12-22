// Parse offscreen without a browsing context. Keep presentation, but remove
// navigation (including refresh and resource hints) before loading srcdoc.
// The frame also has an empty sandbox and a policy ahead of all user markup.
export function htmlPreview(source: string): string {
  const doc = document.implementation.createHTMLDocument('');
  doc.documentElement.innerHTML = source;
  doc.querySelectorAll('script, base, meta, link, iframe, frame, object, embed, animate, set').forEach(el => el.remove());
  doc.querySelectorAll('a, area').forEach(el => {
    el.removeAttribute('href');
    el.removeAttribute('xlink:href');
  });
  const policy = doc.createElement('meta');
  policy.httpEquiv = 'Content-Security-Policy';
  policy.content = "default-src 'none'; style-src 'unsafe-inline'; img-src data:; base-uri 'none'; form-action 'none'";
  doc.head.prepend(policy);
  return '<!doctype html>' + doc.documentElement.outerHTML;
}
