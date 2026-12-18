import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { test, expect } from '../fixtures/router';
import { AGENT_APPS, FAKE_DIR, startAgentSession } from '../fixtures/agents';

for (const scenario of ['accept', 'reject']) {
  test.describe('Codex Daybreak Blue ' + scenario, () => {
    test.use({ routerOpts: async ({}, use, info) => {
      const home = info.outputPath('codex');
      mkdirSync(home, { recursive: true });
      writeFileSync(join(home, 'models_cache.json'), JSON.stringify({ models: [
        { slug: 'fast', available_access_programs: { cyber: ['daybreak_blue'], daybreak_availability: 'available' } },
      ] }));
      await use({ apps: [...AGENT_APPS], extraEnv: {
        PATH: FAKE_DIR + ':' + process.env.PATH, CODEX_HOME: home, CODEX_CONFIG: '', WASH_FAKE_DAYBREAK: scenario,
        WASH_FAKE_DAYBREAK_FILE: info.outputPath('requested'),
      } });
    } });

    if (scenario === 'accept') {
      test('switching before the first prompt opens a Blue thread in the same window', async ({ page, router }, info) => {
        await page.goto(router.url);
        await expect(page.locator('wash-app-session')).toBeVisible();
        const win = await startAgentSession(page);
        const instance = await win.getAttribute('data-wash-instance');
        await win.getByTestId('ai-menubar-session').click();
        await page.getByTestId('ai-menu-daybreak').click();
        await expect(win.getByText(/Daybreak Blue requested for fast/)).toBeVisible();
        expect(readFileSync(info.outputPath('requested'), 'utf8')).toBe('true');
        expect(await win.getAttribute('data-wash-instance')).toBe(instance);
        await win.locator('textarea').fill('first message');
        await win.locator('textarea').press('Enter');
        await expect(win.getByText('Hello from the fake agent.')).toBeVisible();
      });
    }

    test('changes access for this conversation only', async ({ page, router }, info) => {
      await page.goto(router.url);
      await expect(page.locator('wash-app-session')).toBeVisible();
      const win = await startAgentSession(page, 'say something');
      const reply = win.getByText('Hello from the fake agent.');
      await expect(reply).toBeVisible();
      const menu = win.getByTestId('ai-menubar-session');
      const toggle = page.getByTestId('ai-menu-daybreak');
      await menu.click();
      await expect(toggle).toHaveText(/Turn on Daybreak Blue/);
      await toggle.click();
      if (scenario === 'reject') {
        await expect(win.getByText(/Daybreak Blue was not changed/)).toBeVisible();
        expect(readFileSync(info.outputPath('requested'), 'utf8')).toBe('false');
      } else {
        await expect(win.getByText(/Daybreak Blue requested for fast/)).toBeVisible();
        expect(readFileSync(info.outputPath('requested'), 'utf8')).toBe('true');
        await expect(win.getByTestId('agent-config-model').locator('option')).toHaveCount(1);
        await menu.click();
        await expect(toggle).toHaveText(/Turn off Daybreak Blue/);
        await toggle.click();
        await expect(win.getByText(/Daybreak Blue turned off/)).toBeVisible();
        expect(readFileSync(info.outputPath('requested'), 'utf8')).toBe('false');
      }
      await expect(reply).toHaveCount(1);
      await expect(win.getByText(/Should not duplicate replay/)).toHaveCount(0);
      await expect(win.getByTestId('agent-config-model').locator('option')).toHaveCount(2);
      await win.getByTestId('agent-config-model').selectOption('smart');
      await menu.click();
      await expect(page.getByTestId('ai-menu-config-model')).toContainText('Smart');
      await expect(toggle).toHaveCount(0);
    });
  });
}
