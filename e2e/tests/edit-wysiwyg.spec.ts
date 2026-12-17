// wash-edit WYSIWYG markdown — end-to-end. Drives the rich-text
// path with the real router + browser, exercising:
//   - opening a .md file lands in wysiwyg by default (TipTap, not CM)
//   - markdown source renders as styled DOM (heading is an <h1>)
//   - toolbar formatting commands fire (bold roundtrips to **…**)
//   - Ctrl+S persists serialized markdown back to disk
//   - View → Source toggles the same tab into the CodeMirror view
//   - the toggle is a no-op for non-.md files

import { test, expect } from '../fixtures/router';
import { readFileSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';

function seed(root: string): void {
  writeFileSync(
    join(root, 'notes.md'),
    '# Notes\n\nfirst paragraph\n\n- one\n- two\n',
  );
  writeFileSync(join(root, 'copy.md'), 'old');
  writeFileSync(join(root, 'plain.txt'), 'no markdown here\n');
}

test.describe('wash-edit wysiwyg', () => {
  test.use({ routerOpts: { fmRoot: true, fmSeed: seed } });

  async function openEditor(page: import('@playwright/test').Page, router: import('../fixtures/router').RouterHandle) {
    await page.goto(router.url);
    await page.locator('button[title="Apps"]').click();
    await page.locator('[data-testid="start-menu"]').getByRole('button', { name: /Editor/ }).click();
    const editor = page.locator('wash-app-edit');
    await expect(editor).toBeVisible();
    return editor;
  }

  test('opens .md in wysiwyg with rendered heading + toolbar', async ({ page, router }) => {
    const editor = await openEditor(page, router);
    await editor.locator('[data-testid="edit-entry-notes.md"]').dblclick();

    // Wysiwyg host appears for this tab; toolbar is visible.
    const host = editor.locator(`[data-testid="edit-wf-host-${join(router.fmRoot, 'notes.md')}"]`);
    await expect(host).toBeVisible();
    await expect(editor.locator('[data-testid="edit-wf-toolbar"]')).toBeVisible();

    // Heading renders as a real <h1> containing the title text —
    // proving the markdown was parsed (not raw text in a <pre>).
    await expect(host.locator('h1')).toContainText('Notes');
    await expect(host.locator('ul li')).toHaveCount(2);

    // CodeMirror is hidden behind the wysiwyg layer.
    await expect(editor.locator('[data-testid="edit-cm"]')).toBeHidden();
  });

  test('link and image actions use themed dialogs and preserve the selection', async ({page,router})=>{
    const editor=await openEditor(page,router);
    await editor.getByTestId('edit-entry-notes.md').dblclick();
    const body=editor.getByTestId('edit-wf-body');
    await body.click();
    await page.keyboard.press('Control+End');
    await page.keyboard.type('website');
    for(let i=0;i<7;i++) await page.keyboard.press('Shift+ArrowLeft');
    await editor.getByTestId('edit-wf-link').click();
    const link=page.getByRole('dialog',{name:'Link URL'});
    await link.getByRole('textbox').fill('https://example.org');
    await link.getByRole('textbox').press('Enter');
    await expect(body.locator('a[href="https://example.org"]')).toHaveText('website');
    await editor.getByTestId('edit-wf-image').click();
    const image=page.getByRole('dialog',{name:'Image URL or path'});
    await expect(image.getByRole('textbox')).toBeFocused();
    await page.keyboard.press('Escape');
    await expect(image).toHaveCount(0);
    await expect(body.locator('img')).toHaveCount(0);
  });

  test('toolbar bold roundtrips to ** on save', async ({ page, router }) => {
    const editor = await openEditor(page, router);
    await editor.locator('[data-testid="edit-entry-notes.md"]').dblclick();
    const host = editor.locator(`[data-testid="edit-wf-host-${join(router.fmRoot, 'notes.md')}"]`);
    await expect(host.locator('h1')).toContainText('Notes');

    // Focus the editor surface and type some text, then select it
    // and toggle bold. Using keyboard for this keeps the test
    // resilient to TipTap's content-editable selection model.
    const body = host.locator('[data-testid="edit-wf-body"]');
    await body.click();
    await page.keyboard.press('Control+End');
    await page.keyboard.type('emphasized');
    // Select the just-typed word and bold it.
    for (let i = 0; i < 'emphasized'.length; i++) await page.keyboard.press('Shift+ArrowLeft');
    await editor.locator('[data-testid="edit-wf-bold"]').click();

    // Tab now reads dirty.
    const tab = editor.locator(`[data-testid="edit-tab-${join(router.fmRoot, 'notes.md')}"]`);
    await expect(tab).toHaveAttribute('data-dirty', 'true');

    await page.keyboard.press('Control+s');
    // Disk-side first: a successful save is the bedrock for the
    // dirty-clear assertion. We poll briefly so the BE has time to
    // complete the write.
    await expect.poll(() => {
      try { return readFileSync(join(router.fmRoot, 'notes.md'), 'utf8'); }
      catch { return ''; }
    }, { timeout: 5000 }).toContain('**emphasized**');
    const disk = readFileSync(join(router.fmRoot, 'notes.md'), 'utf8');
    expect(disk).toContain('# Notes');

    await expect(tab).not.toHaveAttribute('data-dirty', 'true');
  });

  test('Save As carries newer markdown across the rich editor remount', async ({ page, router }) => {
    const editor = await openEditor(page, router);
    await editor.locator('[data-testid="edit-entry-notes.md"]').dblclick();
    const body = editor.locator('[data-testid="edit-wf-body"]');
    await body.click();
    await page.keyboard.press('Control+End');
    await page.keyboard.type('FIRST');
    await page.keyboard.press('Control+Shift+s');
    const picker = page.locator('[data-testid="edit-picker"]');
    await picker.locator('[data-testid="fp-save-name"]').fill('copy.md');
    await picker.locator('[data-testid="fp-confirm"]').click();
    // Replace starts the actual write synchronously, after the picker's stat.
    const surface = await body.elementHandle();
    await page.locator('[data-testid="fp-replace-confirm"]').evaluate((button, node) => {
      (button as HTMLElement).click();
      (node as HTMLElement).focus();
      document.execCommand('insertText', false, 'SECOND');
    }, surface);
    const path = join(router.fmRoot, 'copy.md');
    const tab = editor.locator(`[data-testid="edit-tab-${path}"]`);
    await expect(tab).toBeVisible();
    expect(readFileSync(path, 'utf8')).toContain('FIRST');
    expect(readFileSync(path, 'utf8')).not.toContain('SECOND');
    await expect(body).toContainText('SECOND');
    await expect(tab).toHaveAttribute('data-dirty', 'true');
    await editor.press('Control+s');
    await expect(tab).not.toHaveAttribute('data-dirty', 'true');
    expect(readFileSync(path, 'utf8')).toContain('SECOND');
  });

  test('Save As over an open Markdown tab leaves an editable rich document', async ({ page, router }) => {
    const editor = await openEditor(page, router);
    await editor.locator('[data-testid="edit-entry-copy.md"]').dblclick();
    const body = editor.locator('[data-testid="edit-wf-body"]:visible');
    await expect(body).toContainText('old');
    await editor.locator('[data-testid="edit-entry-notes.md"]').dblclick();
    await expect(body).toContainText('Notes');
    await editor.press('Control+Shift+s');
    const picker = page.locator('[data-testid="edit-picker"]');
    await picker.locator('[data-testid="fp-save-name"]').fill('copy.md');
    await picker.locator('[data-testid="fp-confirm"]').click();
    await page.locator('[data-testid="fp-replace-confirm"]').click();
    const path = join(router.fmRoot, 'copy.md');
    await expect(editor.locator(`[data-testid="edit-tab-${path}"]`)).toHaveAttribute('data-active', 'true');
    await expect(body).toContainText('Notes', { timeout: 3000 });
    await body.click();
    await page.keyboard.press('Control+End');
    await page.keyboard.type('continued');
    await page.keyboard.press('Control+s');
    await expect.poll(() => readFileSync(path, 'utf8')).toContain('continued');
    expect(readFileSync(path, 'utf8')).toContain('# Notes');
  });

  test('View → Source toggles to CodeMirror', async ({ page, router }) => {
    const editor = await openEditor(page, router);
    await editor.locator('[data-testid="edit-entry-notes.md"]').dblclick();
    const tabID = join(router.fmRoot, 'notes.md');
    await expect(editor.locator(`[data-testid="edit-wf-host-${tabID}"]`)).toBeVisible();

    // Open View menu, click Source.
    await editor.locator('[data-testid="edit-menubar-view"]').click();
    await page.locator('[data-testid="edit-menu-source"]').click();

    // CM is now visible; wysiwyg host hides.
    await expect(editor.locator('[data-testid="edit-cm"]')).toBeVisible();
    await expect(editor.locator(`[data-testid="edit-wf-host-${tabID}"]`)).toBeHidden();
    // CM shows raw markdown.
    await expect(editor.locator('.cm-content')).toContainText('# Notes');

    // Toggle back via Ctrl+Shift+P.
    await page.keyboard.press('Control+Shift+P');
    await expect(editor.locator(`[data-testid="edit-wf-host-${tabID}"]`)).toBeVisible();
    await expect(editor.locator('[data-testid="edit-cm"]')).toBeHidden();
  });

  test('Ctrl+F finds and highlights matches; Escape dismisses', async ({ page, router }) => {
    const editor = await openEditor(page, router);
    await editor.locator('[data-testid="edit-entry-notes.md"]').dblclick();
    const host = editor.locator(`[data-testid="edit-wf-host-${join(router.fmRoot, 'notes.md')}"]`);
    await expect(host.locator('h1')).toContainText('Notes');

    // Ctrl+F from inside the document opens the wysiwyg find bar
    // (NOT CodeMirror's panel — CM stays hidden under the wf layer).
    await host.locator('[data-testid="edit-wf-body"]').click();
    await page.keyboard.press('Control+f');
    const bar = editor.locator('[data-testid="edit-wf-find"]');
    await expect(bar).toBeVisible();
    await expect(bar.locator('[data-testid="edit-wf-find-input"]')).toBeFocused();

    // Type a query — the match highlights in the document and the
    // counter reads 1/1 ("first" appears once in the seed).
    await page.keyboard.type('first');
    await expect(bar.locator('[data-testid="edit-wf-find-count"]')).toHaveText('1/1');
    await expect(host.locator('.wash-find-match')).toHaveCount(1);
    await expect(host.locator('.wash-find-current')).toHaveText('first');

    // Escape closes the bar and drops the highlights.
    await page.keyboard.press('Escape');
    await expect(bar).toBeHidden();
    await expect(host.locator('.wash-find-match')).toHaveCount(0);
  });

  test('Enter cycles matches; Replace All rewrites and saves', async ({ page, router }) => {
    const editor = await openEditor(page, router);
    await editor.locator('[data-testid="edit-entry-notes.md"]').dblclick();
    const host = editor.locator(`[data-testid="edit-wf-host-${join(router.fmRoot, 'notes.md')}"]`);
    await expect(host.locator('h1')).toContainText('Notes');

    // Edit → Find & Replace opens the same bar.
    await editor.locator('[data-testid="edit-menubar-edit"]').click();
    await page.locator('[data-testid="edit-menu-replace"]').click();
    const bar = editor.locator('[data-testid="edit-wf-find"]');
    await expect(bar).toBeVisible();

    // "o" hits "Notes", "one", and "two" (case-insensitive) — Enter
    // advances through all three and wraps back to the first.
    await page.keyboard.type('o');
    const count = bar.locator('[data-testid="edit-wf-find-count"]');
    await expect(count).toHaveText('1/3');
    await page.keyboard.press('Enter');
    await expect(count).toHaveText('2/3');
    await page.keyboard.press('Enter');
    await expect(count).toHaveText('3/3');
    await page.keyboard.press('Enter');
    await expect(count).toHaveText('1/3');

    // Replace all "one" → "uno": doc updates, tab dirties, save
    // round-trips the rewritten markdown to disk.
    await bar.locator('[data-testid="edit-wf-find-input"]').fill('one');
    await bar.locator('[data-testid="edit-wf-replace-input"]').fill('uno');
    await bar.locator('[data-testid="edit-wf-replace-all"]').click();
    await expect(host.locator('ul li').first()).toHaveText('uno');

    const tab = editor.locator(`[data-testid="edit-tab-${join(router.fmRoot, 'notes.md')}"]`);
    await expect(tab).toHaveAttribute('data-dirty', 'true');
    await page.keyboard.press('Control+s');
    await expect.poll(() => {
      try { return readFileSync(join(router.fmRoot, 'notes.md'), 'utf8'); }
      catch { return ''; }
    }, { timeout: 5000 }).toContain('- uno');
  });

  test('non-.md files stay in source view', async ({ page, router }) => {
    const editor = await openEditor(page, router);
    await editor.locator('[data-testid="edit-entry-plain.txt"]').dblclick();
    await expect(editor.locator('[data-testid="edit-cm"]')).toBeVisible();
    await expect(editor.locator('[data-testid="edit-wf-toolbar"]')).toBeHidden();
    // Toggle command is a no-op — wysiwyg host shouldn't appear.
    await page.keyboard.press('Control+Shift+P');
    await expect(editor.locator('[data-testid^="edit-wf-host-"]')).toHaveCount(0);
  });
});
