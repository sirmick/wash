import { test, expect } from '../fixtures/router';
import { AGENT_APPS, FAKE_DIR, closeButtonOf, startAgentSession } from '../fixtures/agents';

test.use({
  routerOpts: {
    apps: [...AGENT_APPS],
    extraEnv: { PATH: `${FAKE_DIR}:${process.env.PATH ?? ''}`, WASH_FAKE_WORKSPACE: '1' },
  },
});

test('scheduled reports survive closing the controller and remain interactive', async ({ page, router }) => {
  await page.goto(router.url);
  await expect(page.locator('wash-app-session')).toBeVisible();
  const win = await startAgentSession(page);
  await win.getByRole('button', { name: 'Schedule', exact: true }).click();
  await page.getByLabel('Name', { exact: true }).fill('Daily digest');
  await page.getByLabel('Task', { exact: true }).fill('Summarize build status');
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(win.getByText('Every 15m')).toBeVisible();
  await closeButtonOf(page, win).click();
  await expect(win).toHaveCount(0);

  const manager = page.locator('wash-app-agents');
  await manager.getByRole('tab', { name: /Scheduled/ }).click();
  await manager.getByText('Run now').click();
  await expect(manager.getByText(/Completed ·/)).toBeVisible();
  await manager.getByText(/● Daily digest/).click();
  await expect(win.getByText(/Scheduled run · Daily digest/)).toBeVisible();
  await win.locator('textarea').fill('Any failures?');
  await win.locator('textarea').press('Enter');
  await expect(win.getByText('Any failures?')).toBeVisible();

  await win.getByText('Every 15m').click();
  await page.getByLabel('Between runs').selectOption('fresh');
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await win.getByText('Run now').click();
  await expect(win.getByText('Any failures?')).toHaveCount(0);
  await expect(win.getByText(/Scheduled run · Daily digest/)).toBeVisible();
  await expect(win.getByText('Summarize build status')).toBeVisible();
  await win.getByText('Pause', { exact: true }).click();
  await expect(win.getByText('Paused', { exact: true })).toBeVisible();
  await win.getByText('Every 15m').click();
  await page.getByText('Remove schedule').click();
  await expect(win.getByRole('button', { name: 'Schedule', exact: true })).toBeVisible();
});

test('internal MCP schedules this conversation without a workspace', async ({ page, router }) => {
  await page.goto(router.url);
  await expect(page.locator('wash-app-session')).toBeVisible();
  const win = await startAgentSession(
    page,
    'workspace schedule {"action":"save","name":"Check","every":"1m","prompt":"Collect stats"}',
  );
  await expect(win.getByText('Every 1m', { exact: true })).toBeVisible();
  await win.locator('textarea').fill('workspace schedule {"action":"run"}');
  await win.locator('textarea').press('Enter');
  await expect(win.getByText(/Scheduled run · Check/)).toBeVisible();
  await expect(win.getByText('Collect stats', { exact: true })).toBeVisible();
});
