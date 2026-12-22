import { readFileSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { test, expect } from '../fixtures/router';

const report = `<!doctype html><html><head><style>h1 {color: rgb(20, 40, 60)}</style></head>
<body><h1>Report</h1>
<img id="inline" src="data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='20' height='10'/%3E">
<img src="https://example.invalid/external.png">
<a href="https://example.invalid/">Link</a>
<script>document.querySelector('h1').remove()</script></body></html>`;

test.use({ routerOpts: { fmRoot: true, fmSeed(root) {
  writeFileSync(join(root, 'report.HTML'), report);
  writeFileSync(join(root, 'notes.txt'), 'notes');
} } });

test('Edit previews the draft in isolation and returns to the same source buffer', async ({ page, router }) => {
  const requests: string[] = [];
  await page.route('https://example.invalid/**', route => {
    requests.push(route.request().url());
    return route.abort();
  });
  await page.goto(router.url);
  await page.locator('button[title="Apps"]').click();
  await page.getByTestId('start-menu').getByRole('button', { name: /Editor/ }).click();
  const edit = page.locator('wash-app-edit');
  await edit.getByTestId('edit-entry-report.HTML').dblclick();
  const cm = edit.getByTestId('edit-cm');
  await cm.locator('.cm-content').click();
  await page.keyboard.press('Control+End');
  await page.keyboard.insertText('<p>Draft</p>');
  await edit.getByTestId('edit-menubar-view').click();
  await page.getByTestId('edit-menu-preview').click();
  const frame = edit.getByTestId('edit-html-preview');
  await expect(frame).toHaveAttribute('sandbox', '');
  const preview = frame.contentFrame();
  await expect(preview.locator('p')).toHaveText('Draft');
  await expect(preview.locator('h1')).toHaveCSS('color', 'rgb(20, 40, 60)');
  await expect(preview.locator('a')).not.toHaveAttribute('href');
  await expect.poll(() => preview.locator('#inline').evaluate((img: HTMLImageElement) => img.naturalWidth)).toBe(20);
  expect(requests).toEqual([]);
  expect(readFileSync(join(router.fmRoot, 'report.HTML'), 'utf8')).toBe(report);
  await edit.getByTestId('edit-status-preview').click();
  await expect(cm).toBeVisible();
  await expect(cm).toContainText('Draft');
  await page.keyboard.press('Control+z');
  await expect(cm).not.toContainText('Draft');
  await page.keyboard.press('Control+Shift+P');
  await expect(frame).toBeVisible();
  await edit.getByTestId('edit-entry-notes.txt').dblclick();
  await expect(frame).toHaveCount(0);
  await expect(cm).toContainText('notes');
});
