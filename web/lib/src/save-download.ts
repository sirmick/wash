import { washAssetUrl } from './assets';

// The in-browser VM and some remote sessions have a wire connection but
// no HTTP ingress. Probe without consuming the one-use GET or its body.
export async function saveDownloadURL(name: string, path: string, testid: string): Promise<boolean> {
  const url = washAssetUrl(path);
  try {
    const response = await fetch(url, {
      method: 'HEAD', mode: 'same-origin', redirect: 'error', signal: AbortSignal.timeout(5000),
    });
    if (response.status !== 204) return false;
  } catch {
    return false;
  }
  clickDownload(name, url, testid);
  return true;
}

// saveDownload drops bytes into the browser's downloads under name via a
// synthetic anchor click — the save half of @wash/fs-client's
// createDownloads. testid lands on the anchor so an e2e can assert the
// trigger fired without depending on the OS download chrome.
export function saveDownload(name: string, chunks: Uint8Array[], testid: string): void {
  const blob = new Blob(chunks as BlobPart[], { type: 'application/octet-stream' });
  const url = URL.createObjectURL(blob);
  clickDownload(name, url, testid);
  // Revoke after a tick so the navigation/save has picked up the URL.
  setTimeout(() => URL.revokeObjectURL(url), 10_000);
}

function clickDownload(name: string, url: string, testid: string): void {
  const a = document.createElement('a');
  a.href = url;
  a.download = name;
  a.dataset.testid = testid;
  a.dataset.name = name;
  document.body.appendChild(a);
  a.click();
  a.remove();
}
