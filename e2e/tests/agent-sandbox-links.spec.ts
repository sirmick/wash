import { readFileSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { test, expect } from '../fixtures/router';
import { AGENT_APPS, FAKE_DIR, closeButtonOf, startAgentSession } from '../fixtures/agents';

const html = '<h1>Build report</h1><script>document.title = "unexpected"</script>';
const env = { PATH: `${FAKE_DIR}:${process.env.PATH ?? ''}`, ACP_FAKE_SCRIPT: '' };
test.use({
  routerOpts: {
    apps: [...AGENT_APPS, 'edit', 'imageview'],
    extraEnv: env,
    fmSeed: (root) => {
      writeFileSync(join(root, 'report one.html'), html);
      writeFileSync(join(root, 'notes.txt'), 'ordinary file');
      writeFileSync(join(root, 'chart.png'), Buffer.from(
        'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==', 'base64'));
      env.ACP_FAKE_SCRIPT = join(root, 'replies.json');
      writeFileSync(env.ACP_FAKE_SCRIPT, JSON.stringify([[
        `![Chart](sandbox:${root}/chart.png)`,
        `[Download report](sandbox:${root}/report%20one.html)`,
        `[Notes](sandbox:${root}/notes.txt)`,
        `[Missing](sandbox:${root}/absent.txt)`,
      ].join('\n\n')]));
    },
  },
});

for (const editor of [false, true]) {
  test(`sandbox links in ${editor ? 'editor tab' : 'Agent window'}`, async ({ page, router }) => {
    await page.goto(router.url);
    await expect(page.locator('wash-app-session')).toBeVisible();
    const host = page.locator(editor ? 'wash-app-edit' : 'wash-app-ai').first();
    if (editor) {
      await router.controlRequest({ t: 'launch', app_id: 'com.wash.edit' });
      await host.getByRole('button', { name: 'Terminal', exact: true }).click();
      await page.getByTestId('edit-menu-agent-codex').click();
      const composer = host.getByTestId('agent-composer');
      await composer.fill('report');
      await composer.press('Enter');
    } else {
      await startAgentSession(page, 'report');
    }
    const chart = host.getByRole('img', { name: 'Chart' });
    await expect(chart).toBeVisible();
    await expect.poll(() => chart.evaluate((img: HTMLImageElement) => img.naturalWidth)).toBeGreaterThan(0);
    await expect(host.getByRole('link', { name: 'Notes' })).toBeVisible();
    await expect(host.getByRole('link', { name: 'Missing' })).toHaveCount(0);
    const saved = page.waitForEvent('download');
    await host.getByRole('link', { name: 'Download report' }).click();
    const file = await saved;
    expect(file.suggestedFilename()).toBe('report one.html');
    expect(readFileSync(await file.path(), 'utf8')).toBe(html);
    await chart.click();
    const viewer = page.locator('wash-app-imageview');
    await expect(viewer.getByTestId('iv-image')).toBeVisible();
    await closeButtonOf(page, viewer).click();
    await host.getByRole('link', { name: 'Notes' }).click();
    await expect(page.locator('wash-app-edit').getByTestId('edit-tab-' + join(router.fmRoot, 'notes.txt'))).toBeVisible();
  });
}
