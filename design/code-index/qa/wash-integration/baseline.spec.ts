import { test, expect } from '../../../../e2e/node_modules/@playwright/test/index.mjs';
import { startRouter, stopRouter } from '../../../../e2e/fixtures/router';
import { mkdirSync, mkdtempSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

test('independent exact-candidate browser baseline', async ({ page }, testInfo) => {
  const cache = mkdtempSync(join(tmpdir(), 'sourcegraph-cache-'));
  const router = await startRouter({
    port: Number(process.env.WASH_PORT_BASE),
    apps: ['session', 'about', 'test', 'term', 'fm', 'bulk', 'edit', 'notify', 'imageview', 'sourcegraph'],
    fmRoot: true,
    fmSeed(root) {
      mkdirSync(join(root, 'internal'), { recursive: true });
      writeFileSync(join(root, 'go.mod'), 'module example.test/sourcegraph\n\ngo 1.25\n');
      writeFileSync(join(root, 'main.go'), 'package main\n\n// Application startup.\nfunc main() {\n\tserve("M2Needle")\n}\n\nfunc serve(message string) {\n\tprintln(message)\n}\n');
      writeFileSync(join(root, 'internal', 'config.go'), 'package internal\n\n// Load reads the application configuration.\nfunc Load() string { return "M2Needle configuration" }\n');
      writeFileSync(join(root, 'README.md'), '# Small service\n\nStart at main.go. The serve function prints its message.\n');
    },
    extraEnv: { XDG_CACHE_HOME: cache },
  });
  const errors: string[] = [];
  page.on('pageerror', error => errors.push(String(error)));
  try {
    await page.goto(router.url);
    await page.locator('button[title="Apps"]').click();
    await page.getByTestId('start-menu').getByRole('button', { name: /^Source graph$/ }).click();
    const app = page.locator('wash-app-sourcegraph');
    await expect(app).toBeVisible();
    await app.getByRole('button', { name: 'Browse…', exact: true }).click();
    const picker = page.getByTestId('sourcegraph-folder-picker');
    await expect(picker).toBeVisible();
    await picker.getByRole('button', { name: 'Cancel', exact: true }).click();
    await expect(picker).not.toBeVisible();
    await app.getByLabel('Absolute source folder').fill(router.fmRoot);
    await app.getByRole('button', { name: 'Select folder', exact: true }).click();
    await expect(app.getByText('Not indexed. Build explicitly.')).toBeVisible();
    await app.getByRole('button', { name: 'Build index', exact: true }).click();
    await expect(app.getByRole('status')).toContainText('Index updated', { timeout: 45_000 });
    await app.getByRole('button', { name: /Reload view/ }).click();
    await expect(app.getByRole('heading', { name: 'Entry points', exact: true })).toBeVisible();
    await expect(app.getByRole('button', { name: 'main', exact: true })).toBeVisible();
    await expect(app.locator('.source-path')).toContainText('main.go');
    const buttonLabels = await app.getByRole('button').allTextContents();
    expect(buttonLabels.some(label => /^[a-f0-9]{64}$/.test(label.trim()))).toBe(false);
    await page.screenshot({ path: testInfo.outputPath('overview.png'), fullPage: true });
    await app.getByRole('button', { name: 'Search', exact: true }).click();
    await app.getByLabel('Search source').fill('M2Needle');
    await app.locator('form').getByRole('button', { name: 'Search', exact: true }).click();
    await expect(app.getByRole('button', { name: 'main.go', exact: true })).toBeVisible();
    await expect(app.locator('.search-snippet').first()).toContainText('M2Needle');
    await app.getByRole('button', { name: 'main.go', exact: true }).click();
    await expect(app.locator('aside pre')).toContainText('M2Needle');
    await page.screenshot({ path: testInfo.outputPath('search-inspect.png'), fullPage: true });
    await app.getByRole('button', { name: 'Relationships', exact: true }).click();
    await expect(app.getByRole('heading', { name: 'Related neighborhood' })).toBeVisible();
    await expect(app.getByText('No relationships returned.')).not.toBeVisible();
    await app.getByRole('button', { name: 'Overview', exact: true }).click();
    await app.getByRole('button', { name: 'main', exact: true }).click();
    await expect(app.locator('aside').getByText('main', { exact: true })).toBeVisible();
    await app.getByRole('button', { name: 'Open in Wash', exact: true }).click();
    const editor = page.locator('wash-app-edit');
    await expect(editor).toBeVisible();
    await expect(editor.getByTestId('edit-status-cursor')).toHaveText('Ln 4, Col 1');
    await page.screenshot({ path: testInfo.outputPath('native-editor.png'), fullPage: true });
    expect(errors).toEqual([]);
  } finally {
    await page.screenshot({ path: testInfo.outputPath('last.png'), fullPage: true }).catch(() => {});
    writeFileSync(testInfo.outputPath('router.log'), router.log());
    writeFileSync(testInfo.outputPath('page-errors.json'), JSON.stringify(errors, null, 2));
    await stopRouter(router);
  }
});
