import { test, expect } from '../../../../e2e/node_modules/@playwright/test/index.mjs';
import { startRouter, stopRouter } from '../../../../e2e/fixtures/router';
import { mkdirSync, mkdtempSync, writeFileSync, unlinkSync, symlinkSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { tmpdir } from 'node:os';
import { createHash } from 'node:crypto';
import { execFileSync, spawnSync } from 'node:child_process';

test('LF caret, Places-owned editor protection, stale and historical locations', async ({ page }, info) => {
 test.setTimeout(180000);
 const cache=mkdtempSync(join(tmpdir(),'native-cache-'));
 const router=await startRouter({port:Number(process.env.WASH_PORT_BASE)+6,apps:['session','about','test','term','fm','bulk','edit','notify','imageview','sourcegraph'],fmRoot:true,fmSeed(root){
  mkdirSync(join(root,'folder with spaces'));
  writeFileSync(join(root,'go.mod'),'module example.com/native\n\ngo 1.25\n');
  writeFileSync(join(root,'main.go'),'package main\n\n/*😀é*/ func main() { println("M2Needle") }\n');
  writeFileSync(join(root,'folder with spaces','note.txt'),'M2Needle note\n');
  writeFileSync(join(root,'README'),'M2Needle extensionless\n');
  writeFileSync(join(root,'line\nbreak.txt'),'M2Needle newline\n');
  writeFileSync(Buffer.concat([Buffer.from(root+'/raw-'),Buffer.from([255]),Buffer.from('.txt')]),'M2Needle raw bytes\n');
  writeFileSync(join(root,'pixel.png'),Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAgAAAAICAIAAABLbSncAAAAKklEQVR4nGK+Y2NzTm7fPrlzaCSDjc2dOzY2mCQDVlEbmzsDqgMQAAD//+8yV15/i6x3AAAAAElFTkSuQmCC','base64'));
  writeFileSync(join(root,'unknown.blob'),Buffer.from([0,1,2,3,255]));
  for(let i=0;i<65;i++)writeFileSync(join(root,`page-${i}.txt`),`M2Needle page ${i}\n`);
  symlinkSync('/tmp',join(root,'escape'));
  for(const args of [['init','-q'],['add','.'],['-c','user.name=QA','-c','user.email=qa@example.invalid','-c','commit.gpgsign=false','commit','-qm','fixture']])execFileSync('git',args,{cwd:root,timeout:15000});
 },extraEnv:{XDG_CACHE_HOME:cache}});
 const evidence:any[]=[];
 try {
  await page.goto(router.url);
  await page.locator('button[title="Apps"]').click();
  await page.getByTestId('start-menu').getByRole('button',{name:'Source graph',exact:true}).click();
  await expect(page.locator('wash-app-sourcegraph')).toBeVisible();
  const request=async(data:any)=>{
   const r=await page.evaluate(async(data)=>{
    const host=document.querySelector('wash-app-sourcegraph')!;
    const w=window.wash.windows().find((x:any)=>x.element==='wash-app-sourcegraph')!;
    const id='qa-'+crypto.randomUUID();
    return await new Promise<any>((resolve,reject)=>{
     const timer=setTimeout(()=>{host.removeEventListener('wash:msg',handler);reject(new Error('QA request timeout '+data.kind));},20000);
     const handler=(e:Event)=>{const m=(e as CustomEvent).detail;if(m.id===id){clearTimeout(timer);host.removeEventListener('wash:msg',handler);resolve(m);}};
     host.addEventListener('wash:msg',handler);window.wash.sendAppMsg(w.instanceID,{...data,id});
    });
   },data);
   evidence.push({request:data,response:r}); writeFileSync(info.outputPath('requests.json'),JSON.stringify(evidence,null,2)); return r;
  };
  const app=page.locator('wash-app-sourcegraph');
  await app.getByLabel('Absolute source folder').fill(router.fmRoot);await app.getByRole('button',{name:'Select folder',exact:true}).click();await expect(app.getByText('Not indexed. Build explicitly.')).toBeVisible();
  const binding=(await request({kind:'source_select_root',arguments:{root:router.fmRoot}})).binding;
  const call=async(operation:string,args:any={})=>{const response=await request({kind:'source_call',binding_id:binding.binding_id,operation,arguments:{root:router.fmRoot,...args}});if(response.error)return {error:response.error};let job=response.job;for(let i=0;!['succeeded','failed','canceled'].includes(job.state)&&i<200;i++){await new Promise(r=>setTimeout(r,25));job=(await request({kind:'source_job_get',job_id:job.id})).job;}expect(['succeeded','failed','canceled']).toContain(job.state);return job.error?{error:job.error}:job.result;};
  await app.getByRole('button',{name:'Build index',exact:true}).click();await expect(app.getByRole('status')).toContainText('Index updated');
  const overview=await call('overview');const main=overview.entry_points[0].definition;const inspected=await call('inspect',{id:main});
  const original=readFileSync(join(router.fmRoot,'main.go'));
  expect(inspected.location.content).toBe(createHash('sha256').update(original).digest('hex'));
  expect(inspected.location.range.start.byte).toBe(Buffer.byteLength('package main\n\n/*😀é*/ '));
  expect((await call('open',{id:main})).state).toBe('opened');
  const editors=page.locator('wash-app-edit');await expect(editors).toHaveCount(1);await expect(editors.first().getByTestId('edit-status-cursor')).toHaveText('Ln 3, Col 9');
  // Bind first editor to real Places Files; Source must not take ownership of it.
  await editors.first().getByTestId('places-fm').click();await expect(editors.first().getByTestId('places-bar')).toHaveAttribute('data-group',/.+/);
  const fileID=(path:Buffer)=>{const h=createHash('sha256');for(const b of [Buffer.from('codeindex.fact.v1'),Buffer.from('file'),path]){const n=Buffer.alloc(8);n.writeBigUInt64BE(BigInt(b.length));h.update(n);h.update(b);}return h.digest('hex');};
  const readme=fileID(Buffer.from('README'));expect((await call('inspect',{id:readme})).file.path).toBe('README');
  expect((await call('open',{id:readme})).state).toBe('opened');await expect(editors).toHaveCount(2);await expect(editors.nth(1).locator('.cm-content')).toContainText('M2Needle extensionless');await expect(editors.first().locator('.cm-content')).toContainText('func main');
  await editors.nth(1).evaluate(el=>{(window as any).nativeEditMessages=[];el.addEventListener('wash:msg',(e:any)=>{if(e.detail.kind==='cmd.open_file')(window as any).nativeEditMessages.push(e.detail);});});
  const history=await call('history',{enrich:true,max_commits:10,limit:200});const change=history.changes.find((c:any)=>c.path==='main.go');expect(change).toBeTruthy();
  writeFileSync(join(router.fmRoot,'main.go'),'package main\n// entirely changed live bytes\nfunc main() {}\n');
  const stale=await call('open',{id:main});expect(stale.state).toBe('opened_stale');expect(stale.location.range).toEqual(inspected.location.range);
  await expect(editors.nth(1).locator('.cm-content')).toContainText('entirely changed live bytes');await expect(editors.nth(1).getByTestId('edit-status-cursor')).toHaveText('Ln 1, Col 1');
  const nativeMessages=await page.evaluate(()=>(window as any).nativeEditMessages);const staleMessage=nativeMessages.find((m:any)=>m.path.endsWith('/main.go'));expect(staleMessage).toBeTruthy();expect(staleMessage.line??0).toBe(0);expect(staleMessage.col??0).toBe(0);evidence.push({staleNativeMessage:staleMessage});
  const historical={commit:change.commit,parent_ordinal:change.parent_ordinal,side:'after',blob:change.after_blob,path:change.path};const old=await call('inspect',{historical});expect(old.excerpt).toBe(original.toString());
  await page.getByRole('button',{name:'Source graph',exact:true}).click();
  await app.getByRole('button',{name:'History',exact:true}).click();const article=app.locator('article').filter({hasText:'main.go · add'});await article.getByRole('button',{name:'Inspect after',exact:true}).click();await expect(app.locator('aside pre')).toContainText('M2Needle');await expect(app.locator('aside pre')).not.toContainText('entirely changed');await expect(app.getByRole('button',{name:'Open in Wash',exact:true})).toHaveCount(0);
  expect((await call('open',{historical})).error.code).toBe('invalid_argument');
  const nohost=spawnSync(join(process.env.WASH_WORKTREE_CODE!,'out/codeindex'),['open',main,'--root',router.fmRoot],{env:{...process.env,XDG_CACHE_HOME:cache},encoding:'utf8',timeout:15000});expect(nohost.status).toBe(1);expect(JSON.parse(nohost.stderr).error.code).toBe('host_unavailable');evidence.push({standaloneOpen:{argv:['open',main,'--root',router.fmRoot],exit:nohost.status,stdout:nohost.stdout,stderr:nohost.stderr}});
  const newline=fileID(Buffer.from('line\nbreak.txt'));expect((await call('open',{id:newline})).state).toBe('opened');await expect(editors.nth(1).locator('.cm-content')).toContainText('M2Needle newline');await expect(editors).toHaveCount(2);
  await page.screenshot({path:info.outputPath('native-history-stale.png')});
 } finally {writeFileSync(info.outputPath('requests.json'),JSON.stringify(evidence,null,2));writeFileSync(info.outputPath('router.log'),router.log());await stopRouter(router);}
});
