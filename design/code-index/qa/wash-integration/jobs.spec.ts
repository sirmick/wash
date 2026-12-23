import { test, expect } from '../../../../e2e/node_modules/@playwright/test/index.mjs';
import { startRouter, stopRouter } from '../../../../e2e/fixtures/router';
import { mkdtempSync, writeFileSync, readFileSync, readdirSync, readlinkSync, realpathSync } from 'node:fs';
import { join } from 'node:path';
import { tmpdir } from 'node:os';
import { execFileSync } from 'node:child_process';

test('live scan job survives reload and window close, explicit cancel preserves publication',async({page},info)=>{
 test.setTimeout(150000);
 const cache=mkdtempSync(join(tmpdir(),'job-cache-'));
 const router=await startRouter({port:Number(process.env.WASH_PORT_BASE)+3,apps:['session','about','test','term','fm','bulk','edit','notify','sourcegraph'],fmRoot:true,fmSeed(root){writeFileSync(join(root,'main.go'),'package main\nfunc main() { println("job baseline") }\n');},extraEnv:{XDG_CACHE_HOME:cache}});
 let stopped:number|undefined;const evidence:any[]=[];
 const cliStatus=()=>JSON.parse(execFileSync(join(process.env.WASH_WORKTREE_CODE!,'out/codeindex'),['status','--root',router.fmRoot],{env:{...process.env,XDG_CACHE_HOME:cache},encoding:'utf8',timeout:15000}));
 const workerPID=()=>{for(const p of readdirSync('/proc')){if(!/^\d+$/.test(p))continue;try{if(readlinkSync(`/proc/${p}/exe`)===realpathSync(join(router.appsDir,'codeindex')))return Number(p);}catch{}}throw new Error('private worker PID not found');};
 const stop=()=>{stopped=workerPID();process.kill(stopped,'SIGSTOP');};
 const resume=()=>{if(stopped){process.kill(stopped,'SIGCONT');stopped=undefined;}};
 const app=page.locator('wash-app-sourcegraph');
 const launch=async()=>{await page.locator('button[title="Apps"]').click();await page.getByTestId('start-menu').getByRole('button',{name:'Source graph',exact:true}).click();await expect(app).toBeVisible();};
 const tap=async()=>{await app.evaluate(el=>{(window as any).qaEvents=[];el.addEventListener('wash:msg',(e:any)=>(window as any).qaEvents.push(e.detail));});};
 const request=async(data:any)=>{const r=await page.evaluate(async data=>{const host=document.querySelector('wash-app-sourcegraph')!;const w=window.wash.windows().find((x:any)=>x.element==='wash-app-sourcegraph')!;const id='jobqa-'+crypto.randomUUID();return await new Promise<any>((resolve,reject)=>{const timer=setTimeout(()=>{host.removeEventListener('wash:msg',h);reject(new Error('request timeout'));},20000);const h=(e:any)=>{if(e.detail.id===id){clearTimeout(timer);host.removeEventListener('wash:msg',h);resolve(e.detail);}};host.addEventListener('wash:msg',h);window.wash.sendAppMsg(w.instanceID,{...data,id});});},data);evidence.push({request:data,response:r});writeFileSync(info.outputPath('jobs.json'),JSON.stringify(evidence,null,2));return r;};
 const eventJob=async()=>await page.evaluate(()=>[...(window as any).qaEvents].reverse().find((m:any)=>m.job?.operation==='scan'&&m.job.state==='running')?.job);
 try{
  await page.goto(router.url);await launch();await tap();
  await app.getByLabel('Absolute source folder').fill(router.fmRoot);await app.getByRole('button',{name:'Select folder',exact:true}).click();await expect(app.getByText('Not indexed. Build explicitly.')).toBeVisible();
  await app.getByRole('button',{name:'Build index',exact:true}).click();await expect(app.getByRole('status')).toContainText('Index updated');
  const before=cliStatus();expect(before.indexed).toBe(true);
  stop();for(let i=0;i<800;i++)writeFileSync(join(router.fmRoot,`slow-${i}.go`),`package main\nfunc Added${i}() string { return "new ${i}" }\n`);
  await tap();await app.getByRole('button',{name:'Refresh',exact:true}).click();await expect.poll(eventJob).toBeTruthy();const running=await eventJob();
  expect(cliStatus().revision).toBe(before.revision);evidence.push({barrier:'real worker SIGSTOP before call; standalone publication unchanged',pid:stopped,job:running});
  const busy=await request({kind:'source_call',binding_id:running.binding_id,operation:'scan',arguments:{root:router.fmRoot}});expect(busy.error.code).toBe('busy');expect(busy.active_job_id).toBe(running.id);
  // Give the production 200ms save debounce a chance to flush, then reload the actual browser.
  await expect(app.locator('footer')).toContainText('running');await page.waitForTimeout(300);
  await page.reload();await expect(app).toBeVisible();await expect(app.locator('footer')).toContainText('running');
  const rejoined=await request({kind:'source_job_get',job_id:running.id});expect(rejoined.job.id).toBe(running.id);expect(rejoined.job.state).toBe('running');
  resume();await expect.poll(async()=> (await request({kind:'source_job_get',job_id:running.id})).job.state,{timeout:45000}).toBe('succeeded');
  const after=cliStatus();expect(after.revision).not.toBe(before.revision);
  // Second controlled job: close the window, then restore access in a new instance.
  stop();writeFileSync(join(router.fmRoot,'later.go'),'package main\nfunc Later() {}\n');
  const b=(await request({kind:'source_select_root',arguments:{root:router.fmRoot}})).binding;
  const accepted=await request({kind:'source_call',binding_id:b.binding_id,operation:'scan',arguments:{root:router.fmRoot}});const id=accepted.job.id;
  expect(cliStatus().revision).toBe(after.revision);
  const win=await page.evaluate(()=>window.wash.windows().find((x:any)=>x.element==='wash-app-sourcegraph')!.windowID);await page.evaluate(id=>window.wash.closeWindow(id),win);await expect(app).toHaveCount(0);await launch();
  await app.getByLabel('Absolute source folder').fill(router.fmRoot);await app.getByRole('button',{name:'Select folder',exact:true}).click();
  // Explicit reprovision proves service ownership survives; observe whether UI rediscovers the job itself.
  const fresh=(await request({kind:'source_select_root',arguments:{root:router.fmRoot}})).binding;expect(fresh.binding_id).toBe(b.binding_id);
  const preserved=await request({kind:'source_job_get',job_id:id});expect(preserved.job.state).toBe('running');
  await expect(app.getByRole('button',{name:'Cancel job',exact:true})).toBeEnabled();
  await expect(app.locator('footer')).toContainText('running');
  await page.screenshot({path:info.outputPath('reopened-running.png')});
  evidence.push({reopenedFooter:await app.locator('footer').innerText(),preservedJob:id});
  await app.getByRole('button',{name:'Cancel job',exact:true}).click();
  // Observe the real UI cancellation request reaching sourcegraphd before resuming the worker.
  await page.waitForTimeout(100);resume();
  await expect.poll(async()=> (await request({kind:'source_job_get',job_id:id})).job.state).toBe('canceled');expect(cliStatus().revision).toBe(after.revision);
  // A cancellation after success must retain that success.
  expect((await request({kind:'source_job_cancel',job_id:running.id})).job.state).toBe('succeeded');
 }finally{resume();writeFileSync(info.outputPath('jobs.json'),JSON.stringify(evidence,null,2));writeFileSync(info.outputPath('router.log'),router.log());await stopRouter(router);}
});
