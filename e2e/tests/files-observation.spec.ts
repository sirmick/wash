import { mkdirSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { test, expect } from '../fixtures/router';

test.use({
  routerOpts: {
    apps: ['session', 'fm', 'commander', 'session-summary'],
    fmSeed: (root) => {
      mkdirSync(join(root, 'empty'));
      writeFileSync(join(root, 'private.txt'), 'private contents');
    },
  },
});

test('Commander sees each Files directory before navigation and never the selection', async ({ page, router }) => {
  await page.goto(router.url);
  await expect(page.locator('wash-app-session')).toBeVisible();
  const launch = (app_id: string) => router.controlRequest({ t: 'launch', app_id });
  await launch('com.wash.fm');
  const files = page.locator('wash-app-fm');
  const observe = (instance: string) => page.evaluate((id) => window.wash.observe('local', id), instance);
  const first = files.first();
  const file = first.getByTestId('fm-entry-private.txt');
  await expect(file).toBeVisible();
  const id = (await first.getAttribute('data-wash-instance'))!;
  const initial = await observe(id);
  expect(initial.source).toBe('export');
  expect(JSON.parse(initial.content!)).toEqual({ directory: router.fmRoot });
  expect(initial.revision).toBeTruthy();
  await file.click();
  expect((await observe(id)).revision).toBe(initial.revision);
  await first.getByTestId('fm-entry-empty').dblclick();
  const empty = join(router.fmRoot, 'empty');
  await expect.poll(async () => (await observe(id)).content).toBe(JSON.stringify({ directory: empty }));
  expect((await observe(id)).revision).not.toBe(initial.revision);

  await launch('com.wash.fm');
  await expect(files).toHaveCount(2);
  await expect(files.last().getByTestId('fm-entry-private.txt')).toBeVisible();
  await launch('com.wash.session-summary');
  const app = page.locator('wash-app-session-summary');
  await app.getByTestId('commander-menu-file').click();
  await page.getByTestId('commander-inspect').click();
  const preview = app.getByTestId('commander-preview');
  await expect(preview).toContainText(empty);
  const inputs = JSON.parse(await preview.innerText()) as Array<{ content: string }>;
  expect(inputs.map((x) => x.content).sort()).toEqual([router.fmRoot, empty]);
  await expect(preview).not.toContainText('private');
  expect(router.log()).not.toContain('wash-commander: tick');
});
