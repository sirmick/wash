// wash-fm: tree-view file manager. The tree is rooted at the
// first list_ok the BE delivers, which is $HOME for a default
// launch. Tests that want a deterministic shape send their own
// initial `list` app_msg pointing at a tmp fixture.

import { test, expect } from '../fixtures/router';
import { mkdtempSync, writeFileSync, mkdirSync, symlinkSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

async function navigate(page: import('@playwright/test').Page, path: string) {
  const input = page.locator('[data-testid="fm-path"]');
  // Wait for fm's initial list_ok to land. Until it does, the path
  // bar is empty AND a stray setPathInputValue(home) is queued
  // behind the BE round-trip — typing+Enter NOW races that callback
  // and the navigation silently gets overwritten by $HOME.
  await expect(input).not.toHaveValue('');
  await input.fill(path);
  await input.press('Enter');
  // selectPath sets the input synchronously on Enter; toHaveValue
  // confirms our fill survived and wasn't blown away by a late
  // initial list_ok.
  await expect(input).toHaveValue(path);
}

test.describe('file manager', () => {
  // fm spawns its own router + BE per test, then navigates via the
  // path bar (which races BE list_ok arrival against the 5s default
  // expect timeout). Under heavy concurrent load — the runner's
  // parallel-workers mode is the obvious case — the round-trip is
  // borderline at the 10s playwright.config default. Give the
  // describe block a wider window.
  test.setTimeout(20_000);

  test('the Files toolbar wraps without pushing actions outside a narrow window', async ({ page, router }) => {
    await page.goto(router.url);
    await router.controlRequest({ t: 'launch', app_id: 'com.wash.fm' });
    const app = page.locator('wash-app-fm');
    await expect(app).toBeVisible();
    const id = Number(await app.getAttribute('data-wash-window'));
    await page.evaluate(id => window.wash.resizeWindow(id, 420, 450), id);
    await expect.poll(async () => (await app.boundingBox())!.width).toBeLessThanOrEqual(420);
    const frame = (await app.boundingBox())!;
    const list = (await app.getByTestId('fm-list').boundingBox())!;
    for (const action of ['fm-path', 'fm-upload', 'fm-toggle-preview', 'places-ai']) {
      const control = app.getByTestId(action);
      await expect(control).toBeVisible();
      const box = (await control.boundingBox())!;
      expect(box.x + box.width).toBeLessThanOrEqual(frame.x + frame.width);
      expect(box.y + box.height).toBeLessThanOrEqual(list.y);
    }
  });

  test('launches and lists the home directory', async ({ page, router }) => {
    await page.goto(router.url);
    await page.locator('button[title="Apps"]').click();
    await page.getByRole('button', { name: /Files/ }).click();

    const fm = page.locator('wash-app-fm');
    await expect(fm).toBeVisible();
    const path = page.locator('[data-testid="fm-path"]');
    await expect(path).not.toHaveValue('');
    const list = page.locator('[data-testid="fm-list"]');
    await expect(list).toBeVisible();
    await expect(list).not.toBeEmpty();
  });

  test('tree expand: click folder to expand inline, click file to preview', async ({ page, router }) => {
    const root = mkdtempSync(join(tmpdir(), 'wash-fm-tree-'));
    mkdirSync(join(root, 'sub'));
    writeFileSync(join(root, 'top.txt'), 'top-level\n');
    writeFileSync(join(root, 'sub', 'note.txt'), 'inside subdir\n');

    await page.goto(router.url);
    await page.locator('button[title="Apps"]').click();
    await page.getByRole('button', { name: /Files/ }).click();
    await expect(page.locator('wash-app-fm')).toBeVisible();
    await navigate(page, root);

    await expect(page.locator('[data-testid="fm-entry-top.txt"]')).toBeVisible();
    await expect(page.locator('[data-testid="fm-entry-sub"]')).toBeVisible();

    // Double-click sub to navigate in (single click only selects;
    // dirs require an explicit open gesture).
    await page.locator('[data-testid="fm-entry-sub"]').dblclick();
    await expect(page.locator('[data-testid="fm-entry-note.txt"]')).toBeVisible();
    await expect(page.locator('[data-testid="fm-entry-top.txt"]')).toBeVisible();

    await page.locator('[data-testid="fm-entry-note.txt"]').click();
    await expect(page.locator('[data-testid="fm-preview"]')).toHaveText(/inside subdir/);
    await expect(page.locator('[data-testid="fm-path"]')).toHaveValue(join(root, 'sub', 'note.txt'));
  });

  test('binary files are not previewed', async ({ page, router }) => {
    const root = mkdtempSync(join(tmpdir(), 'wash-fm-bin-'));
    writeFileSync(join(root, 'image.bin'), Buffer.from([0, 1, 2, 3, 0, 4]));

    await page.goto(router.url);
    await page.locator('button[title="Apps"]').click();
    await page.getByRole('button', { name: /Files/ }).click();
    await expect(page.locator('wash-app-fm')).toBeVisible();
    await navigate(page, root);

    await page.locator('[data-testid="fm-entry-image.bin"]').click();
    await expect(page.locator('[data-testid="fm-preview"]')).toHaveText(/\(binary,/);
  });

  test('right-click row opens context menu with Open / Cut / Copy / Paste / Copy path / Show info', async ({ page, router }) => {
    const root = mkdtempSync(join(tmpdir(), 'wash-fm-ctx-'));
    writeFileSync(join(root, 'foo.txt'), 'hi\n');

    await page.goto(router.url);
    await page.locator('button[title="Apps"]').click();
    await page.getByRole('button', { name: /Files/ }).click();
    await expect(page.locator('wash-app-fm')).toBeVisible();
    await navigate(page, root);

    await page.locator('[data-testid="fm-entry-foo.txt"]').click({ button: 'right' });
    const menu = page.locator('[data-testid="fm-context-menu"]');
    await expect(menu).toBeVisible();
    await expect(page.locator('[data-testid="fm-ctx-open"]')).toBeVisible();
    await expect(page.locator('[data-testid="fm-ctx-cut"]')).toBeVisible();
    await expect(page.locator('[data-testid="fm-ctx-copy"]')).toBeVisible();
    // Files clipboard is empty → Paste greyed out (visible, not clickable).
    await expect(page.locator('[data-testid="fm-ctx-paste"]')).toBeVisible();
    await expect(page.locator('[data-testid="fm-ctx-paste"]')).toHaveCSS('cursor', 'not-allowed');
    await expect(page.locator('[data-testid="fm-ctx-copy-path"]')).toBeVisible();
    await expect(page.locator('[data-testid="fm-ctx-info"]')).toBeVisible();

    await page.locator('[data-testid="fm-ctx-info"]').click();
    await expect(menu).toBeHidden();
    await expect(page.locator('[data-testid="fm-info"]')).toBeVisible();
    await expect(page.locator('[data-testid="fm-info"]')).toContainText('foo.txt');
    await expect(page.locator('[data-testid="fm-info"]')).toContainText('Permissions');
  });

  test('sort menu: toggle show-hidden surfaces dotfiles', async ({ page, router }) => {
    const root = mkdtempSync(join(tmpdir(), 'wash-fm-hide-'));
    writeFileSync(join(root, 'visible.txt'), 'v\n');
    writeFileSync(join(root, '.dotfile'), 'd\n');

    await page.goto(router.url);
    await page.locator('button[title="Apps"]').click();
    await page.getByRole('button', { name: /Files/ }).click();
    await expect(page.locator('wash-app-fm')).toBeVisible();
    await navigate(page, root);

    await expect(page.locator('[data-testid="fm-entry-visible.txt"]')).toBeVisible();
    await expect(page.locator('[data-testid="fm-entry-.dotfile"]')).toHaveCount(0);

    await page.locator('[data-testid="fm-sort"]').click();
    await page.locator('[data-testid="fm-show-hidden"]').click();
    await expect(page.locator('[data-testid="fm-entry-.dotfile"]')).toBeVisible();
  });

  test('symlinks: shown, follow on double-click', async ({ page, router }) => {
    const root = mkdtempSync(join(tmpdir(), 'wash-fm-link-'));
    mkdirSync(join(root, 'real'));
    writeFileSync(join(root, 'real', 'inside.txt'), 'inside\n');
    symlinkSync('real', join(root, 'link'));

    await page.goto(router.url);
    await page.locator('button[title="Apps"]').click();
    await page.getByRole('button', { name: /Files/ }).click();
    await expect(page.locator('wash-app-fm')).toBeVisible();
    await navigate(page, root);

    const linkRow = page.locator('[data-testid="fm-entry-link"]');
    await expect(linkRow).toBeVisible();
    await expect(linkRow).toHaveAttribute('data-type', 'symlink');

    await linkRow.dblclick();
    await expect(page.locator('[data-testid="fm-entry-inside.txt"]')).toBeVisible();
  });

  test('path bar autocompletes from BE matches', async ({ page, router }) => {
    const root = mkdtempSync(join(tmpdir(), 'wash-fm-auto-'));
    mkdirSync(join(root, 'apples'));
    mkdirSync(join(root, 'apricot'));
    writeFileSync(join(root, 'banana.txt'), 'b\n');

    await page.goto(router.url);
    await page.locator('button[title="Apps"]').click();
    await page.getByRole('button', { name: /Files/ }).click();
    await expect(page.locator('wash-app-fm')).toBeVisible();

    // Type fixture + "/ap" → completions for apples + apricot.
    const input = page.locator('[data-testid="fm-path"]');
    await input.click();
    await input.fill(root + '/ap');

    // Dropdown should show both ap*-prefix dirs.
    const dropdown = page.locator('[data-testid="fm-complete"]');
    await expect(dropdown).toBeVisible();
    await expect(page.locator('[data-testid="fm-complete-0"]')).toBeVisible();
    // Two matches (apples/, apricot/) — banana doesn't match prefix.
    await expect(dropdown.locator('[data-testid^="fm-complete-"]')).toHaveCount(2);

    // ArrowDown to second, Enter picks + navigates.
    await input.press('ArrowDown');
    await input.press('Enter');
    await expect(page.locator('[data-testid="fm-path"]')).toHaveValue(join(root, 'apricot'));
  });

  test('up button: walks the selection to the parent', async ({ page, router }) => {
    const root = mkdtempSync(join(tmpdir(), 'wash-fm-up-'));
    mkdirSync(join(root, 'inner'));
    writeFileSync(join(root, 'inner', 'leaf.txt'), 'leaf\n');

    await page.goto(router.url);
    await page.locator('button[title="Apps"]').click();
    await page.getByRole('button', { name: /Files/ }).click();
    await expect(page.locator('wash-app-fm')).toBeVisible();
    await navigate(page, root);

    await page.locator('[data-testid="fm-entry-inner"]').dblclick();
    await page.locator('[data-testid="fm-entry-leaf.txt"]').click();
    await expect(page.locator('[data-testid="fm-path"]')).toHaveValue(join(root, 'inner', 'leaf.txt'));

    await page.locator('[data-testid="fm-up"]').click();
    await expect(page.locator('[data-testid="fm-path"]')).toHaveValue(join(root, 'inner'));
    await page.locator('[data-testid="fm-up"]').click();
    await expect(page.locator('[data-testid="fm-path"]')).toHaveValue(root);
  });
});

// A menu is anchored to viewport coordinates, so anything that moves the
// window under it has to close it — otherwise it hangs in mid-air over
// whatever is now there. The shell's titlebar drag calls preventDefault()
// on pointerdown, which suppresses the compatibility mousedown, so a menu
// watching for mousedown never heard the gesture at all.
test('dragging a window closes an open menu', async ({ page, router }) => {
  test.setTimeout(20_000);
  await page.goto(router.url);
  await page.locator('button[title="Apps"]').click();
  await page.getByRole('button', { name: /Files/ }).click();
  await expect(page.locator('wash-app-fm')).toBeVisible();

  await page.locator('[data-testid="fm-sort"]').click();
  const menu = page.locator('[data-testid="fm-sort-menu"]');
  await expect(menu).toBeVisible();

  const titlebar = page.locator('.wash-window').first().locator('.wash-titlebar');
  const bar = (await titlebar.boundingBox())!;
  await page.mouse.move(bar.x + 80, bar.y + 6);
  await page.mouse.down();
  await page.mouse.move(bar.x + 180, bar.y + 60, { steps: 4 });
  await page.mouse.up();

  await expect(menu).toHaveCount(0);
});
