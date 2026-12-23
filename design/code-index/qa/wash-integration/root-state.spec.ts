import { test, expect } from '../../../../e2e/node_modules/@playwright/test/index.mjs';
import { startRouter, stopRouter } from '../../../../e2e/fixtures/router';
import { mkdtempSync, mkdirSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

test('UI paging stale reload, filter/root switch and browser restore',async({page},info)=>{
 const cache=mkdtempSync(join(tmpdir(),'state-cache-'));
 const router=await startRouter({port:Number(process.env.WASH_PORT_BASE)+4,apps:['session','about','test','term','fm','bulk','edit','notify','sourcegraph'],fmRoot:true,fmSeed(root){
  mkdirSync(join(root,'alpha'));mkdirSync(join(root,'beta'));
  for(let i=0;i<65;i++)writeFileSync(join(root,'alpha',`a-${i}.txt`),`AlphaMarker ${i}\n`);
  writeFileSync(join(root,'beta','beta.txt'),'BetaMarker independent root\n');
 },extraEnv:{XDG_CACHE_HOME:cache}});
 const app=page.locator('wash-app-sourcegraph');
 const choose=async(root:string)=>{await app.getByLabel('Absolute source folder').fill(root);await app.getByRole('button',{name:'Select folder',exact:true}).click();};
 const search=async(text:string)=>{await app.getByRole('button',{name:'Search',exact:true}).first().click();await app.getByLabel('Search source').fill(text);await app.locator('form').getByRole('button',{name:'Search',exact:true}).click();};
 try{
  await page.goto(router.url);await page.locator('button[title="Apps"]').click();await page.getByTestId('start-menu').getByRole('button',{name:'Source graph',exact:true}).click();await expect(app).toBeVisible();
  await choose(join(router.fmRoot,'alpha'));await expect(app.getByText('Not indexed. Build explicitly.')).toBeVisible();await app.getByRole('button',{name:'Build index',exact:true}).click();await expect(app.getByRole('status')).toContainText('Index updated');
  await search('AlphaMarker');await expect(app.locator('.search-snippet')).toHaveCount(40);await app.getByRole('button',{name:'More results',exact:true}).click();await expect(app.locator('.search-snippet')).toHaveCount(65);
  await search('AlphaMarker');await expect(app.locator('.search-snippet')).toHaveCount(40);
  writeFileSync(join(router.fmRoot,'alpha','new.txt'),'AlphaMarker newest\n');
  await app.getByRole('button',{name:'Refresh',exact:true}).click();await expect(app.getByRole('status')).toContainText('Reload the view');
  await app.getByRole('button',{name:'More results',exact:true}).click();await expect(app.getByRole('alert')).toContainText('stale_revision');await expect(app.locator('.search-snippet')).toHaveCount(40);await expect(app.getByRole('button',{name:'More results',exact:true})).toBeDisabled();
  await app.getByRole('button',{name:'Reload view',exact:true}).click();await expect(app.getByRole('alert')).toHaveCount(0);await app.getByRole('button',{name:'More results',exact:true}).click();await expect(app.locator('.search-snippet')).toHaveCount(66);
  await search('BetaMarker');await expect(app.locator('.search-snippet')).toHaveCount(0);await expect(app.getByText('No results.')).toBeVisible();
  await choose(join(router.fmRoot,'beta'));await expect(app.getByText('Not indexed. Build explicitly.')).toBeVisible();await expect(app.locator('aside pre')).toHaveCount(0);
  await app.getByRole('button',{name:'Build index',exact:true}).click();await expect(app.getByRole('button',{name:'Refresh',exact:true})).toBeVisible();await expect(app.getByRole('heading',{name:'Entry points',exact:true})).toBeVisible();await search('BetaMarker');await expect(app.locator('.search-snippet')).toHaveCount(1);await app.getByRole('button',{name:'beta.txt',exact:true}).click();await expect(app.locator('aside pre')).toContainText('BetaMarker independent root');
  await page.waitForTimeout(300);await page.reload();await expect(app).toBeVisible();await expect(app.getByLabel('Absolute source folder')).toHaveValue(join(router.fmRoot,'beta'));await expect(app.getByLabel('Search source')).toHaveValue('BetaMarker');await expect(app.locator('aside pre')).toContainText('BetaMarker independent root');await expect(app.locator('aside pre')).not.toContainText('AlphaMarker');
  await page.screenshot({path:info.outputPath('restored-beta.png')});
 }finally{writeFileSync(info.outputPath('router.log'),router.log());await stopRouter(router);}
});
