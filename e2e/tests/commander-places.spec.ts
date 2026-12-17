import { test, expect } from '../fixtures/router';
import { AGENT_APPS, FAKE_DIR, startAgentSession } from '../fixtures/agents';

test.use({
  routerOpts: {
    apps: [...AGENT_APPS, 'commander', 'session-summary', 'edit', 'fm', 'term'],
    extraEnv: { PATH: `${FAKE_DIR}:${process.env.PATH ?? ''}` },
    fmRoot: true,
  },
});

test('Places companions join the Agent project immediately without inference', async ({ page, router }) => {
  test.setTimeout(45_000);
  await page.goto(router.url);
  const agent = await startAgentSession(page, undefined, { cwd: router.fmRoot });
  const agentID = await agent.getAttribute('data-wash-instance');
  const winID = Number(await agent.getAttribute('data-wash-window'));
  const commander = page.locator('wash-app-session-summary');
  await router.controlRequest({ t: 'launch', app_id: 'com.wash.session-summary' });
  await commander.getByRole('tab', { name: 'Window titles' }).click();
  await commander.getByTestId('commander-actions-' + agentID).click();
  await page.getByTestId('commander-edit-' + agentID).click();
  await commander.getByTestId('commander-group').fill('Device bring-up');
  await commander.getByTestId('commander-save').click();
  await commander.getByRole('tab', { name: 'Summary', exact: true }).click();
  const project = commander.getByRole('button', { name: /Device bring-up/ });
  await expect(project).toContainText('1');

  for (const [i, app] of ['edit', 'fm', 'term'].entries()) {
    await page.evaluate(id => window.wash.focusWindow(id), winID);
    await agent.getByTestId('places-' + app).click();
    await expect(page.locator('wash-app-' + app)).toBeVisible();
    await expect(project).toContainText(String(i + 2));
  }
  await page.reload();
  await expect(project).toContainText('4');
  expect(router.log()).not.toContain('wash-commander: tick');
});
