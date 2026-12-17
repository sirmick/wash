import { test, expect } from '../fixtures/router';
import { AGENT_APPS, FAKE_DIR, startAgentSession } from '../fixtures/agents';

test.use({
  routerOpts: {
    apps: [...AGENT_APPS, 'edit'],
    extraEnv: { PATH: `${FAKE_DIR}:${process.env.PATH ?? ''}`, WASH_FAKE_WORKSPACE: '1' },
  },
});

test('Wash reset keeps the controller and its schedule, even with a provider reset command', async ({
  page,
  router,
}) => {
  await page.goto(router.url);
  await expect(page.locator('wash-app-session')).toBeVisible();
  const win = await startAgentSession(page, 'previous context');
  await expect(win.getByText('Hello from the fake agent.')).toBeVisible();
  const composer = win.getByTestId('agent-composer');
  await win.getByTestId('ai-menubar-file').click();
  await page.getByTestId('ai-menu-schedule').click();
  await page.getByLabel('Task', { exact: true }).fill('Check the build');
  await page.getByLabel('Between runs').selectOption('reset');
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(win.getByText('Every 15m')).toBeVisible();
  await composer.fill('/res');
  const reset = win.getByRole('button', { name: '/reset', exact: true });
  await expect(reset).toHaveCount(1);
  await reset.click();
  await composer.press('Enter');
  await expect(win.getByText(/Conversation reset\./)).toBeVisible();
  await expect(win.getByText('previous context')).toHaveCount(0);
  await expect(win.getByText('Every 15m')).toBeVisible();
  await composer.fill('after manual reset');
  await composer.press('Enter');
  await expect(win.getByText('Hello from the fake agent.')).toBeVisible();
  await win.getByTestId('ai-menubar-file').click();
  await page.getByTestId('ai-menu-schedule').click();
  await page.getByText('Run now', {exact:true}).click();
  await expect(win.getByText(/Scheduled run ·/)).toBeVisible();
  await expect(win.getByText('after manual reset')).toHaveCount(0);
  await expect(win.getByText('Check the build', { exact: true })).toBeVisible();
  await expect(page.locator('wash-app-ai')).toHaveCount(1);
});

test('editor tab follows /reset before the agent advertises any commands', async ({ page, router }) => {
  await page.goto(router.url);
  await expect(page.locator('wash-app-session')).toBeVisible();
  await router.controlRequest({ t: 'launch', app_id: 'com.wash.edit' });
  const edit = page.locator('wash-app-edit').first();
  await edit.getByRole('button', { name: 'Terminal', exact: true }).click();
  await page.getByTestId('edit-menu-agent-codex').click();
  const composer = edit.getByTestId('agent-composer');
  await composer.fill('/reset');
  await expect(edit.getByRole('button', { name: '/reset', exact: true })).toBeVisible();
  await composer.press('Enter');
  await expect(edit.getByText(/Conversation reset\./)).toBeVisible();
  await composer.fill('hello from the editor');
  await composer.press('Enter');
  await expect(edit.getByText('Hello from the fake agent.')).toBeVisible();
  await expect(page.locator('wash-app-ai')).toHaveCount(0);
});
