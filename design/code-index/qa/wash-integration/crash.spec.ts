import { test, expect } from '../../../../e2e/node_modules/@playwright/test/index.mjs';
import { startRouter, stopRouter } from '../../../../e2e/fixtures/router';
import { mkdtempSync, writeFileSync, readFileSync, readdirSync, readlinkSync, realpathSync } from 'node:fs';
import { join } from 'node:path';
import { tmpdir } from 'node:os';
import { execFileSync } from 'node:child_process';

test('private worker and service loss preserve index and report unknown outcome',async({page},info)=>{
 test.setTimeout(150000);
 const cache=mkdtempSync(join(tmpdir(),'job-cache-'));
 const router=await startRouter({port:Number(process.env.WASH_PORT_BASE)+5,apps:['session','about','test','term','fm','bulk','edit','notify','sourcegraph'],fmRoot:true,fmSeed(root){writeFileSync(join(root,'main.go'),'package main\nfunc main() { println("job baseline") }\n');},extraEnv:{XDG_CACHE_HOME:cache}});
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
  await app.getByLabel('Absolute source folder').fill(router.fmRoot);await app.getByRole('button',{name:'Select folder',exact:true}).click();await expect(app.getByText('Not indexed. Build explicitly.')).toBeVisible();await app.getByRole('button',{name:'Build index',exact:true}).click();await expect(app.getByRole('status')).toContainText('Index updated');
  const before=cliStatus();const binding=(await request({kind:'source_select_root',arguments:{root:router.fmRoot}})).binding;
  stop();writeFileSync(join(router.fmRoot,'pending.go'),'package main\nfunc Pending() {}\n');
  const first=(await request({kind:'source_call',binding_id:binding.binding_id,operation:'scan',arguments:{root:router.fmRoot}})).job;
  expect(first.state).toBe('running');expect(cliStatus().revision).toBe(before.revision);
  process.kill(stopped!,'SIGKILL');stopped=undefined;
  let failed:any;await expect.poll(async()=>{failed=(await request({kind:'source_job_get',job_id:first.id})).job;return failed.state;}).toBe('failed');expect(failed.outcome_unknown).toBe(true);expect(failed.error.retryable).toBe(false);expect(cliStatus().revision).toBe(before.revision);
  // Recreate a real idle worker by a status read, then stop it before a second scan.
  const statusJob=(await request({kind:'source_call',binding_id:binding.binding_id,operation:'status',arguments:{root:router.fmRoot}})).job;
  await expect.poll(async()=> (await request({kind:'source_job_get',job_id:statusJob.id})).job.state).toBe('succeeded');stop();
  const second=(await request({kind:'source_call',binding_id:binding.binding_id,operation:'scan',arguments:{root:router.fmRoot}})).job;
  let service:number|undefined;for(const pid of readdirSync('/proc')){if(!/^\d+$/.test(pid))continue;try{const argv=readFileSync(`/proc/${pid}/cmdline`,'utf8').split('\0');if(argv[0]===join(router.appsDir,'wash-sourcegraphd')&&readlinkSync(`/proc/${pid}/exe`)===realpathSync(join(router.appsDir,'wash'))){service=Number(pid);break;}}catch{}}
  expect(service).toBeTruthy();evidence.push({privateServicePID:service,interruptedJob:second.id,priorRevision:before.revision});process.kill(service!,'SIGKILL');resume();
  await router.waitForLog(/app com.wash.sourcegraphd crashed/);
  const restored=(await request({kind:'source_select_root',arguments:{root:router.fmRoot}})).binding;expect(restored.binding_id).toBe(binding.binding_id);
  const recovered=(await request({kind:'source_job_get',job_id:second.id})).job;expect(recovered.state).toBe('failed');expect(recovered.outcome_unknown).toBe(true);expect(recovered.error.code).toBe('io_failure');expect(cliStatus().revision).toBe(before.revision);
  // No action was replayed: pending.go stays outside the published revision.
  await page.screenshot({path:info.outputPath('after-private-restart.png')});
 }finally{resume();writeFileSync(info.outputPath('jobs.json'),JSON.stringify(evidence,null,2));writeFileSync(info.outputPath('router.log'),router.log());await stopRouter(router);}
});
