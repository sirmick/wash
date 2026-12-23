import { test, expect } from '@playwright/test';
import { startRouter, stopRouter } from '../fixtures/router';
import { mkdirSync, mkdtempSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

test('Source graph real service preview', async ({ page }, testInfo) => {
  const cache = mkdtempSync(join(tmpdir(), 'sourcegraph-cache-'));
  const router = await startRouter({
    port: 35080,
    apps: ['session', 'about', 'test', 'term', 'fm', 'bulk', 'edit', 'notify', 'imageview', 'sourcegraph'],
    fmRoot: true,
    fmSeed(root) {
      mkdirSync(join(root, 'internal'), { recursive: true });
      mkdirSync(join(root, 'ignored'), {recursive:true});
      writeFileSync(join(root,'.gitignore'),'ignored/\n');
      writeFileSync(join(root,'ignored','bad.go'),'package bad\nfunc IgnoredMarker() {}\n');
      writeFileSync(join(root, 'go.mod'), 'module example.test/sourcegraph\n\ngo 1.25\n');
      writeFileSync(join(root, 'main.go'), 'package main\n\n// Application startup.\nfunc main() {\n\tserve("M2Needle")\n}\n\nfunc serve(message string) {\n\tprintln(message)\n}\n');
      writeFileSync(join(root, 'internal', 'config.go'), 'package internal\n\n// Load reads the application configuration.\nfunc Load() string { return "M2Needle configuration" }\n');
      writeFileSync(join(root, 'README.md'), '# Small service\n\nStart at main.go. The serve function prints its message.\n');
    },
    extraEnv: { XDG_CACHE_HOME: cache },
  });
  const errors: string[] = [];
  page.on('pageerror', error => errors.push(String(error)));
  try {
    await page.goto(router.url);
    await page.locator('button[title="Apps"]').click();
    await page.getByTestId('start-menu').getByRole('button', { name: /^Source graph$/ }).click();
    const app = page.locator('wash-app-sourcegraph');
    await expect(app).toBeVisible();
    await app.getByRole('button', { name: 'Open folder…', exact: true }).click();
    const picker = page.getByTestId('sourcegraph-folder-picker');
    await expect(picker).toBeVisible();
    await picker.getByTestId('fp-path').fill(router.fmRoot);
    await picker.getByTestId('fp-path').press('Enter');
    await picker.getByTestId('fp-confirm').click();
    await expect(picker).not.toBeVisible();
    await expect(app.getByText('This folder has no index yet')).toBeVisible();
    await expect(app.getByRole('tab', {name:'Search'})).toBeDisabled();
    await expect(app.getByRole('tab', {name:'History'})).toBeDisabled();
    await expect(app.locator('aside')).toHaveCount(0);
    await app.getByRole('button', {name:'Index folder',exact:true}).click();
    await app.getByRole('tab', {name:'Log',exact:true}).click();
    await expect(app.locator('.xterm')).toBeVisible();
    await expect(app.getByRole('log')).toContainText('scan: succeeded', {timeout:45000});
    await expect(app.getByRole('log')).toContainText('Git ignore rules enabled');
    await expect(app.getByRole('log')).not.toContainText('succeeded — Publishing');
    await page.screenshot({path:testInfo.outputPath('log.png'),fullPage:true});
    await app.getByRole('tab', {name:'Overview',exact:true}).click();
    await expect(app.getByRole('heading',{name:'Entry points',exact:true})).toBeVisible();
    await expect(app.getByRole('button', { name: 'main', exact: true })).toBeVisible();
    await expect(app.locator('.source-path')).toContainText('main.go');
    const buttonLabels = await app.getByRole('button').allTextContents();
    expect(buttonLabels.some(label => /^[a-f0-9]{64}$/.test(label.trim()))).toBe(false);
    await page.screenshot({ path: testInfo.outputPath('overview.png'), fullPage: true });
    await app.getByRole('tab', { name: 'Search', exact: true }).click();
    const query = app.getByLabel('Search source');
    const submit = app.locator('form').getByRole('button', { name: 'Search', exact: true });
    await expect(query).toBeVisible();
    await query.fill('   ');
    await query.press('Enter');
    await expect(submit).toBeDisabled({timeout: 2000});
    await app.getByRole('tab', {name: /^Log/}).click();
    await expect(app.getByRole('log')).not.toContainText('search text required');
    await app.getByRole('tab', { name: 'History', exact: true }).click();
    await expect(app.getByText('No cached commits.')).toBeVisible();
    await app.getByRole('tab', { name: 'Search', exact: true }).click();
    await query.fill('IgnoredMarker');
    await query.press('Enter');
    await expect(app.getByText('No results.')).toBeVisible();
    await query.clear();
    await expect(app.getByText('No results.')).toHaveCount(0);
    await expect(submit).toBeDisabled();
    await expect(app.getByRole('alert')).toHaveCount(0);
    await app.getByLabel('Search source').fill('M2Needle');
    await app.locator('form').getByRole('button', { name: 'Search', exact: true }).click();
    await expect(app.getByRole('button', { name: 'main.go', exact: true })).toBeVisible();
    await expect(app.locator('.search-snippet').first()).toContainText('M2Needle');
    await app.getByRole('button', { name: 'main.go', exact: true }).click();
    await expect(app.locator('aside pre')).toContainText('M2Needle');
    await page.screenshot({ path: testInfo.outputPath('search-inspect.png'), fullPage: true });
    await app.getByRole('tab', { name: 'Relationships', exact: true }).click();
    await expect(app.locator('.rel-node.center')).toContainText('main.go');
    await expect(app.locator('.rel-node').filter({hasText:'serve()'})).toBeVisible();
    await app.locator('.rel-node').filter({hasText:'main()'}).dblclick();
    await expect(app.locator('.rel-node.center')).toContainText('main()');
    await expect(app.locator('.rel-node')).toHaveCount(3);
    await expect(app.getByRole('alert')).toHaveCount(0);
    await expect(app.locator('.rel-line').filter({hasText:'calls'})).toBeVisible();
    await page.screenshot({path:testInfo.outputPath('relationships.png')});
    await app.locator('.rel-line').filter({hasText:'calls'}).click();
    await expect(app.locator('aside mark')).toContainText('serve');
    await expect(app.locator('aside .target .num')).toHaveText('5');
    await app.getByRole('button',{name:'Back',exact:true}).click();
    await expect(app.locator('.rel-node.center')).toContainText('main.go');
    await app.getByRole('button',{name:'Forward',exact:true}).click();
    await expect(app.locator('.rel-node.center')).toContainText('main()');
    await app.getByRole('button',{name:'List',exact:true}).click();
    await expect(app.locator('.rel-list')).toContainText('Callees');
    await app.getByRole('button',{name:'Filters',exact:true}).click();
    await app.getByLabel('Inferred relationships').uncheck();
    await expect(app.locator('.rel-list')).not.toContainText('Callees');
    await app.getByLabel('Inferred relationships').check();
    await app.getByRole('button',{name:'Filters',exact:true}).click();
    await app.getByRole('button',{name:'Graph',exact:true}).click();
    await app.getByRole('button',{name:'Zoom in'}).click();
    const canvas=app.locator('.rel-canvas');
    const world=app.locator('.rel-world');
    const original=await world.getAttribute('style');
    const rect=(await canvas.boundingBox())!;
    await page.mouse.move(rect.x+12,rect.y+10);
    await page.mouse.down();
    await page.mouse.move(rect.x+70,rect.y+60);
    await page.mouse.up();
    await expect(world).not.toHaveAttribute('style',original!);
    await app.getByRole('button',{name:'Fit graph'}).click();
    await app.locator('.rel-node').filter({hasText:'serve()'}).click({button:'right'});
    await page.getByText('Expand relationships',{exact:true}).click();
    await expect(app.getByText('Loading relationships…')).not.toBeVisible();
    await expect(app.locator('.rel-line')).toHaveCount(3);
    await app.getByLabel('Relationship depth').selectOption('2');
    await expect(app.locator('.rel-line')).toHaveCount(3);
    await app.getByRole('tab', { name: 'Overview', exact: true }).click();
    await app.getByRole('button', { name: 'main', exact: true }).click();
    await expect(app.locator('aside .symbol')).toHaveText('main');
    await expect(app.getByRole('alert')).toHaveCount(0);
    await app.getByRole('button', { name: 'Open in Wash', exact: true }).click();
    const editor = page.locator('wash-app-edit');
    await expect(editor).toBeVisible();
    await expect(editor.getByTestId('edit-status-cursor')).toHaveText('Ln 4, Col 1');
    await page.screenshot({ path: testInfo.outputPath('native-editor.png'), fullPage: true });
    expect(errors).toEqual([]);
  } finally {
    await page.screenshot({ path: testInfo.outputPath('last.png'), fullPage: true }).catch(() => {});
    writeFileSync(testInfo.outputPath('router.log'), router.log());
    writeFileSync(testInfo.outputPath('page-errors.json'), JSON.stringify(errors, null, 2));
    await stopRouter(router);
  }
});

test('Explore the indexed Wash Image Viewer entry point', async ({page}, testInfo) => {
  const root=process.env.SOURCEGRAPH_WASH_CHECKOUT, cache=process.env.SOURCEGRAPH_WASH_CACHE;
  test.skip(!root || !cache, 'Requires a separately indexed Wash checkout');
  const router=await startRouter({
    port:35080, apps:['session','test','fm','bulk','edit','notify','imageview','sourcegraph'],
    extraEnv:{XDG_CACHE_HOME:cache!}
  });
  const errors:string[]=[];
  page.on('pageerror',e=>errors.push(String(e)));
  try {
    await page.goto(router.url);
    await page.locator('button[title="Apps"]').click();
    await page.getByTestId('start-menu').getByRole('button',{name:'Source graph',exact:true}).click();
    const app=page.locator('wash-app-sourcegraph');
    await app.getByRole('button',{name:'Open folder…',exact:true}).click();
    const picker=page.getByTestId('sourcegraph-folder-picker');
    await picker.getByTestId('fp-path').fill(root!);
    await picker.getByTestId('fp-path').press('Enter');
    await picker.getByTestId('fp-confirm').click();
    await app.getByRole('tab',{name:'Search'}).click();
    const query=app.getByLabel('Search source');
    await query.fill('apps/imageview/be/cmd/main.go');
    await query.press('Enter');
    await app.getByRole('button',{name:'apps/imageview/be/cmd/main.go',exact:true}).first().click();
    await app.getByRole('tab',{name:'Relationships'}).click();
    await app.locator('.rel-node').filter({hasText:'main()'}).first().dblclick();
    await expect(app.locator('.rel-node.center')).toContainText('main()');
    await expect(app.locator('.rel-node')).toHaveCount(4);
    await expect(app.locator('.rel-node').filter({hasText:'imageview.Def()'})).toBeVisible();
    await expect(app.locator('.rel-node').filter({hasText:'sdk.Main()'})).toBeVisible();
    await expect(app.locator('.rel-line')).toHaveCount(3);
    await expect(app.locator('aside .symbol')).toHaveText('main');
    await page.screenshot({path:testInfo.outputPath('imageview.png')});
    await app.locator('.rel-line').filter({hasText:'calls'}).first().click();
    await expect(app.locator('aside .target .num')).toHaveText('12');
    await page.screenshot({path:testInfo.outputPath('evidence.png')});
    await app.locator('.rel-node').filter({hasText:'sdk.Main()'}).dblclick();
    await expect(app.locator('.rel-node.center')).toContainText('sdk.Main()');
    await expect(app.locator('[data-kind="group"]')).not.toHaveCount(0);
    await page.screenshot({path:testInfo.outputPath('sdk.png')});
    await app.locator('[data-kind="group"]').first().click();
    await expect(app.getByText('Collapse',{exact:true})).toBeVisible();
    await app.getByRole('button',{name:'Back',exact:true}).click();
    await expect(app.locator('.rel-node.center')).toContainText('main()');
    await app.locator('.rel-node.center').press('Escape');
    await expect(app.locator('aside')).toHaveCount(0);
    expect(errors).toEqual([]);
  } finally {
    await page.screenshot({path:testInfo.outputPath('last.png')}).catch(()=>{});
    writeFileSync(testInfo.outputPath('router.log'),router.log());
    await stopRouter(router);
  }
});
