import { test, expect } from '../../../../e2e/node_modules/@playwright/test/index.mjs';
import { startRouter, stopRouter } from '../../../../e2e/fixtures/router';
import { mkdtempSync, writeFileSync, readFileSync, readdirSync, readlinkSync, realpathSync } from 'node:fs';
import { join } from 'node:path';
import { tmpdir } from 'node:os';
import { execFileSync } from 'node:child_process';

test('actual websocket disconnect rejoins one running Source job without replay',async({page},info)=>{
 test.setTimeout(150000);
 const cache=mkdtempSync(join(tmpdir(),'job-cache-'));
 const router=await startRouter({port:Number(process.env.WASH_PORT_BASE)+7,apps:['session','about','test','term','fm','bulk','edit','notify','sourcegraph'],fmRoot:true,fmSeed(root){writeFileSync(join(root,'main.go'),'package main\nfunc main() { println("job baseline") }\n');},extraEnv:{XDG_CACHE_HOME:cache}});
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
  await page.addInitScript(()=>{const Original=window.WebSocket;(window as any).qaSockets=[];window.WebSocket=class extends Original{constructor(url:any,protocols?:any){super(url,protocols);(window as any).qaSockets.push(this);}};});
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
  const reconnectCursor=router.logCursor();
  await page.evaluate(()=>(window as any).qaSockets.filter((s:any)=>s.readyState===1).forEach((s:any)=>s.close(4000,'QA real websocket interruption')));
  await router.waitForLog(/shell: connect conn=/,15000,reconnectCursor);
  await expect(app).toBeVisible();await expect(app.locator('footer')).toContainText('running');
  const rejoined=await request({kind:'source_job_get',job_id:running.id});expect(rejoined.job.id).toBe(running.id);expect(rejoined.job.state).toBe('running');
  resume();await expect.poll(async()=> (await request({kind:'source_job_get',job_id:running.id})).job.state,{timeout:45000}).toBe('succeeded');
  const after=cliStatus();expect(after.revision).not.toBe(before.revision);
  await page.screenshot({path:info.outputPath('websocket-rejoined.png')});
 }finally{resume();writeFileSync(info.outputPath('jobs.json'),JSON.stringify(evidence,null,2));writeFileSync(info.outputPath('router.log'),router.log());await stopRouter(router);}
});
