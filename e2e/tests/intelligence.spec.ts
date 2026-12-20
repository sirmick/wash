import { existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { test, expect } from '../fixtures/router';

test.use({ routerOpts: { apps: ['session', 'commander', 'session-summary', 'inference', 'settings', 'term'] } });

test('independent ACP brief, project and pinned title on the ordinary taskbar', async ({ page, router }) => {
  test.setTimeout(60000);
  const dir = join(router.xdgConfigHome, 'wash');
  mkdirSync(dir, { recursive: true });
  const stub = join(dir, 'brief.cjs');
  writeFileSync(
    stub,
    `#!/usr/bin/env node
const send=x=>console.log(JSON.stringify({jsonrpc:'2.0',...x}));
require('node:readline').createInterface({input:process.stdin}).on('line',line=>{
  const {id,method,params}=JSON.parse(line);
  if(method==='initialize')send({id,result:{protocolVersion:1,agentCapabilities:{}}});
  if(method==='session/new'){
    if(params.mcpServers.length)process.exit(3);
    send({id,result:{sessionId:'brief-only'}});
  }
  if(method==='session/prompt'){
    const text=JSON.stringify({goal:'Inspect the receive ring',state:'active',project:'FPGA Ethernet',title:'DMA tests'});
    for(const part of [text.slice(0,9),text.slice(9)]) send({method:'session/update',params:{sessionId:'brief-only',update:{sessionUpdate:'agent_message_chunk',content:{type:'text',text:part}}}});
    send({id,result:{stopReason:'end_turn'}});
  }
});
`,
    { mode: 0o700 },
  );
  const agents = join(dir, 'agents.json');
  writeFileSync(
    agents,
    JSON.stringify({ agents: { codex: { command: stub } }, launch: { mode: { codex: 'read-only' } } }),
  );
  await page.goto(router.url);
  await router.controlRequest({ t: 'launch', app_id: 'com.wash.settings' });
  const settings = page.locator('wash-app-settings');
  await settings.getByRole('button', { name: 'Intelligence', exact: true }).click();
  const panel = settings.locator('wash-settings-panel-inference');
  await panel.getByLabel('Interactive catalog').selectOption('openai');
  await panel.getByRole('button', { name: 'Save interactive default' }).click();
  await expect
    .poll(() => JSON.parse(readFileSync(agents, 'utf8')).launch)
    .toMatchObject({ catalog: 'openai', mode: { codex: 'read-only' } });
  await panel.getByLabel('Background catalog').selectOption('openai');
  await panel.getByRole('button', { name: 'Save background default' }).click();
  const config = () => JSON.parse(readFileSync(join(dir, 'commander.json'), 'utf8'));
  await expect.poll(() => config().catalog).toBe('openai');
  await panel.getByRole('tab', { name: 'Providers' }).press('ArrowRight');
  await expect(panel.getByRole('tab', { name: 'Commander' })).toHaveAttribute('aria-selected', 'true');
  await panel.getByRole('tab', { name: 'Commander' }).press('ArrowRight');
  await expect(panel.getByRole('tab', { name: 'Privacy & data' })).toBeFocused();
  await panel.getByLabel('Allow remote processing for Commander').check();
  await expect.poll(() => config().hosted).toBe(true);
  await router.controlRequest({ t: 'launch', app_id: 'com.wash.term' });
  const term = page.locator('wash-app-term');
  await expect(term).toContainText(/\$|#|>/);
  await router.controlRequest({ t: 'launch', app_id: 'com.wash.session-summary' });
  const app = page.locator('wash-app-session-summary');
  await app.getByTestId('commander-menu-file').click();
  await page.getByTestId('commander-inspect').click();
  await expect(app.getByTestId('commander-preview')).toContainText('pty-tail');
  await expect(app).not.toContainText('FPGA Ethernet');
  await app.getByTestId('commander-menu-file').click();
  await page.getByTestId('commander-refresh').click();
  await expect(app).toContainText('FPGA Ethernet');
  await expect(app).toContainText('Inspect the receive ring');
  const pills = page.getByTestId('taskbar-pill');
  await expect(pills.filter({ hasText: 'DMA tests' })).toHaveCount(1);
  await app.getByRole('tab', { name: 'Summary' }).press('End');
  await expect(app.getByRole('tab', { name: 'Window titles' })).toHaveAttribute('aria-selected', 'true');
  const id = await term.getAttribute('data-wash-instance');
  await app.getByTestId('commander-actions-' + id).click();
  await page.getByTestId('commander-edit-' + id).click();
  await app.getByTestId('commander-pin').fill('RTL verification');
  await app.getByTestId('commander-group').fill('Chip bring-up');
  await app.getByTestId('commander-save').click();
  await expect(pills.filter({ hasText: 'RTL verification' })).toHaveCount(1);
  await page.reload();
  await expect(pills.filter({ hasText: 'RTL verification' })).toHaveCount(1);
  await expect(app).toContainText('Chip bring-up');
  await pills.filter({ hasText: 'RTL verification' }).click({ button: 'right' });
  await page.getByTestId('window-ctx-name').click();
  const rename = page.getByRole('dialog', { name: 'Taskbar title' });
  await rename.getByRole('textbox').fill('Pinned from taskbar');
  await rename.getByRole('textbox').press('Enter');
  await expect(pills.filter({ hasText: 'Pinned from taskbar' })).toHaveCount(1);
  await pills.filter({ hasText: 'Commander' }).click();
  await app.getByRole('button', { name: /Chip bring-up/ }).click();
  await app.getByLabel('Include in briefs').uncheck();
  await expect
    .poll(() => JSON.stringify(JSON.parse(readFileSync(join(dir, 'commander-projects.json'), 'utf8'))))
    .toContain('"excluded":true');
  await app.getByTestId('commander-menu-file').click();
  await page.getByTestId('commander-inspect').click();
  await expect(app.getByTestId('commander-preview')).toHaveText('No eligible inputs.');
  expect(router.log()).not.toContain('agentd: acp session started');
});

test('selecting a one-shot provider is a draft until saved', async ({ page, router }) => {
  await page.goto(router.url);
  await router.controlRequest({ t: 'launch', app_id: 'com.wash.settings' });
  const settings = page.locator('wash-app-settings');
  await settings.getByRole('button', { name: 'Intelligence', exact: true }).click();
  const provider = settings.getByLabel('One-shot provider');
  await provider.selectOption('ollama');
  const config = join(router.xdgConfigHome, 'wash', 'inference.json');
  await settings.getByPlaceholder('Required').fill('sample');
  expect(existsSync(config)).toBe(false);
  await settings.getByRole('button', { name: 'Save configuration' }).click();
  await expect.poll(() => existsSync(config)).toBe(true);
  const saved = () => JSON.parse(readFileSync(config, 'utf8'));
  await expect.poll(() => saved().default).toBe('ollama');
  expect(saved().connections[0].model).toBe('sample');
  await provider.selectOption('');
  expect(saved().default).toBe('ollama');
  await settings.getByRole('button', { name: 'Save configuration' }).click();
  await expect.poll(() => saved().default).toBeUndefined();
});
