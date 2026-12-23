import { test, expect } from '../../../../e2e/node_modules/@playwright/test/index.mjs';
import { startRouter, stopRouter } from '../../../../e2e/fixtures/router';
import { mkdirSync, mkdtempSync, writeFileSync, unlinkSync, symlinkSync } from 'node:fs';
import { join } from 'node:path';
import { tmpdir } from 'node:os';
import { createHash } from 'node:crypto';
import { execFileSync } from 'node:child_process';

test('real native targets, paging, and standalone read parity', async ({ page }, info) => {
 test.setTimeout(180000);
 const cache=mkdtempSync(join(tmpdir(),'native-cache-'));
 const router=await startRouter({port:Number(process.env.WASH_PORT_BASE)+2,apps:['session','about','test','term','fm','bulk','edit','notify','imageview','sourcegraph'],fmRoot:true,fmSeed(root){
  mkdirSync(join(root,'folder with spaces'));
  writeFileSync(join(root,'go.mod'),'module example.com/native\n\ngo 1.25\n');
  writeFileSync(join(root,'main.go'),'package main\r\n\r\n/*😀é*/ func main() { println("M2Needle") }\r\n');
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
  const binding=(await request({kind:'source_select_root',arguments:{root:router.fmRoot}})).binding;
  expect(binding).toBeTruthy();expect(binding.index).toBe('');expect(binding.native_context??'').toBe('');
  const call=async(operation:string,args:any={})=>{
   const response=await request({kind:'source_call',binding_id:binding.binding_id,operation,arguments:{root:router.fmRoot,...args}});
   if(response.error)return {error:response.error};
   let job=response.job;
   for(let i=0;!['succeeded','failed','canceled'].includes(job.state)&&i<200;i++){
    await new Promise(r=>setTimeout(r,50));job=(await request({kind:'source_job_get',job_id:job.id})).job;
   }
   expect(['succeeded','failed','canceled']).toContain(job.state);
   return job.error?{error:job.error}:job.result;
  };
  expect((await call('status')).indexed).toBe(false);
  expect((await call('scan')).revision).toBeTruthy();
  const overview=await call('overview',{limit:200});
  const main=overview.entry_points.find((x:any)=>x.kind==='main'||x.definition)?.definition;
  expect(main).toBeTruthy();
  const inspected=await call('inspect',{id:main});expect(inspected.definition.name).toBe('main');
  expect((await call('open',{id:main})).state).toBe('opened');
  const editor=page.locator('wash-app-edit');await expect(editor).toHaveCount(1);
  await expect(editor.getByTestId('edit-status-cursor')).toHaveText('Ln 3, Col 9');
  await call('open',{id:main});await expect(editor).toHaveCount(1);
  await page.screenshot({path:info.outputPath('unicode-caret.png')});
  expect((await call('open',{directory:'.'})).state).toBe('opened');
  await expect(page.locator('wash-app-fm')).toBeVisible();
  await expect(page.locator('wash-app-fm').getByTestId('fm-entry-main.go')).toBeVisible();
  expect((await call('open',{directory:'folder with spaces'})).state).toBe('opened');
  await expect(page.locator('wash-app-fm').getByTestId('fm-entry-note.txt')).toBeVisible();
  for(const directory of ['', '/tmp', '..','folder with spaces/../','escape']) expect((await call('open',{directory})).error).toBeTruthy();
  const first=await call('search',{text:'M2Needle',limit:10});expect(first.hits.length).toBe(10);
  let cursor=first.next_cursor;const ids=first.hits.map((h:any)=>h.id);
  while(cursor){const next=await call('search',{text:'M2Needle',limit:10,revision:first.revision,cursor});ids.push(...next.hits.map((h:any)=>h.id));cursor=next.next_cursor;}
  expect(new Set(ids).size).toBe(ids.length);expect(ids.length).toBeGreaterThan(65);
  const cli=(op:string,args:any={})=>JSON.parse(execFileSync(join(process.env.WASH_WORKTREE_CODE!,'out/codeindex'),[op,'--root',router.fmRoot,'--request',JSON.stringify({root:router.fmRoot,...args})],{env:{...process.env,XDG_CACHE_HOME:cache},encoding:'utf8',timeout:15000}));
  expect(cli('search',{text:'M2Needle',limit:10,revision:first.revision})).toEqual(first);
  for(const [op,args] of [['overview',{limit:200}],['inspect',{id:main}],['related',{id:main}],['history',{}],['status',{}]] as const)expect(await call(op,args)).toEqual(cli(op,args));
  // Fixture IDs use the public model.FileID encoding, then real Inspect verifies each record.
  const fileID=(path:Buffer)=>{const h=createHash('sha256');for(const b of [Buffer.from('codeindex.fact.v1'),Buffer.from('file'),path]){const n=Buffer.alloc(8);n.writeBigUInt64BE(BigInt(b.length));h.update(n);h.update(b);}return h.digest('hex');};
  const fileIDs=['pixel.png','unknown.blob','README','line\nbreak.txt'].map(p=>fileID(Buffer.from(p)));
  fileIDs.push(fileID(Buffer.concat([Buffer.from('raw-'),Buffer.from([255]),Buffer.from('.txt')])));
  const files:any[]=[];
  for(const id of fileIDs){const item=await call('inspect',{id});if(item.file)files.push(item);}
  const find=(name:string)=>files.find(x=>x.file.path===name);
  expect(find('pixel.png')).toBeTruthy();
  expect((await call('open',{id:find('pixel.png').file.id})).state).toBe('opened');
  await expect(page.locator('wash-app-imageview')).toBeVisible();
  await expect(page.locator('wash-app-imageview').getByTestId('iv-thumb-pixel.png')).toBeVisible();
  await expect.poll(()=>page.locator('wash-app-imageview img').evaluateAll(es=>es.some((x:any)=>x.naturalWidth>0))).toBe(true);
  await page.screenshot({path:info.outputPath('image-first.png')});
  await call('open',{id:find('pixel.png').file.id});
  await expect.poll(()=>page.locator('wash-app-imageview img').evaluateAll(es=>es.some((x:any)=>x.naturalWidth>0))).toBe(true);
  expect((await call('open',{id:find('unknown.blob').file.id})).error.code).toBe('unsupported');
  const raw=files.find(x=>typeof x.file.path==='object');expect(raw).toBeTruthy();expect(raw.file.path).toEqual({base64:Buffer.concat([Buffer.from('raw-'),Buffer.from([255]),Buffer.from('.txt')]).toString('base64')});expect(raw.excerpt).toContain('M2Needle raw bytes');
  expect((await call('open',{id:raw.file.id})).error.code).toBe('unsupported');
  writeFileSync(join(router.fmRoot,'main.go'),'package main\n// moved\n\n\nfunc main() {}\n');
  expect((await call('open',{id:main})).state).toBe('opened_stale');
  unlinkSync(join(router.fmRoot,'main.go'));expect((await call('open',{id:main})).state).toBe('missing_target');
  await call('scan');expect((await call('search',{text:'M2Needle',limit:10,revision:first.revision,cursor:first.next_cursor})).error.code).toBe('stale_revision');
  await page.screenshot({path:info.outputPath('native-last.png')});
 } finally {writeFileSync(info.outputPath('requests.json'),JSON.stringify(evidence,null,2));writeFileSync(info.outputPath('router.log'),router.log());await stopRouter(router);}
});
