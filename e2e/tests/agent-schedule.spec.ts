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
  const scheduleMenu = async () => {
    await win.getByTestId('ai-menubar-file').click();
    await page.getByTestId('ai-menu-schedule').click();
  };
  await expect(win.getByTestId('schedule-status')).toHaveCount(0);
  await scheduleMenu();
  await page.getByLabel('Name', { exact: true }).fill('Daily digest');
  await page.getByLabel('Task', { exact: true }).fill('Summarize build status');
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(win.getByText('Every 15m')).toBeVisible();
  await closeButtonOf(page, win).click();
  await expect(win).toHaveCount(0);

  const manager = page.locator('wash-app-agents');
  await manager.getByRole('tab', { name: /Scheduled/ }).click();
  await manager.getByLabel('Actions for Daily digest').click();
  await page.getByText('Run now', { exact: true }).click();
  await expect(manager.getByText(/Completed ·/)).toBeVisible();
  await manager.getByText(/● Daily digest/).click();
  await expect(win.getByText(/Scheduled run · Daily digest/)).toBeVisible();
  await win.locator('textarea').fill('Any failures?');
  await win.locator('textarea').press('Enter');
  await expect(win.getByText('Any failures?')).toBeVisible();

  await closeButtonOf(page, win).click();
  await expect(win).toHaveCount(0);
  await manager.getByLabel('Actions for Daily digest').click();
  await page.getByText('Restart fresh…', { exact: true }).click();
  await page.getByRole('button', { name: 'Restart fresh', exact: true }).click();
  await manager.getByText(/● Daily digest/).click();
  await expect(win.getByText('Summarize build status')).toBeVisible();
  await expect(win.getByText('Any failures?')).toHaveCount(0);
  await win.locator('textarea').fill('More detail?');
  await win.locator('textarea').press('Enter');
  await expect(win.getByText('More detail?')).toBeVisible();

  await win.getByText('Every 15m').click();
  await expect(page.getByLabel('Between runs')).toHaveValue('continue');
  await page.getByLabel('Between runs').selectOption('fresh');
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await scheduleMenu();
  await page.getByText('Run now', { exact: true }).click();
  await expect(win.getByText('More detail?')).toHaveCount(0);
  await expect(win.getByText(/Scheduled run · Daily digest/)).toBeVisible();
  await expect(win.getByText('Summarize build status')).toBeVisible();
  await scheduleMenu();
  await page.getByText('Pause', { exact: true }).click();
  await expect(win.getByText('Paused', { exact: true })).toBeVisible();
  await win.getByText('Every 15m').click();
  await page.getByText('Remove schedule…').click();
  await page.getByText('Remove schedule', { exact: true }).click();
  await expect(win.getByTestId('schedule-status')).toHaveCount(0);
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
