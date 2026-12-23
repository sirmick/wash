import { test, expect } from '../../../../e2e/node_modules/@playwright/test/index.mjs';
import { startRouter, stopRouter } from '../../../../e2e/fixtures/router';
import { mkdtempSync, mkdirSync, writeFileSync, readFileSync, realpathSync, existsSync } from 'node:fs';
import { join, resolve } from 'node:path';
import { tmpdir } from 'node:os';
import { spawn, execFileSync } from 'node:child_process';
import { createConnection } from 'node:net';
import { createHash } from 'node:crypto';

test('actual live Source worktrees reviewer policy lifecycle and CLI MCP parity',async({page},info)=>{
 test.setTimeout(240000);
 const scratch=mkdtempSync(join(tmpdir(),'live-agent-'));const socket=join(scratch,'probe.sock');
 const script=resolve('..','design/code-index/qa/wash-integration/live_probe.py');
 const controller=spawn('/usr/bin/python3',[script,'--server',socket],{stdio:['ignore','ignore','pipe']});
 const log:any[]=[];let controllerErrors='';controller.stderr.on('data',x=>controllerErrors+=x);
 const probe=async(req:any):Promise<any>=>{const r=await new Promise<any>((res,rej)=>{const s=createConnection(socket);let b='';s.setTimeout(90000);s.on('connect',()=>s.write(JSON.stringify(req)+'\n'));s.on('data',x=>{b+=x;if(b.includes('\n')){s.end();try{res(JSON.parse(b.split('\n')[0]));}catch(e){rej(e);}}});s.on('error',rej);s.on('timeout',()=>{s.destroy();rej(new Error('private probe timeout'));});});log.push({request:req,response:r});writeFileSync(info.outputPath('probe.json'),JSON.stringify(log,null,2),{mode:0o600});expect(r.probe_error).toBeUndefined();return r;};
 await expect.poll(()=>existsSync(socket)).toBe(true);
 const rawSource:string[]=[];
 page.on('websocket',ws=>ws.on('framereceived',ev=>{const b=typeof ev.payload==='string'?Buffer.from(ev.payload):ev.payload;if(b.length<8)return;const raw=b.subarray(8).toString('utf8');if(raw.includes('source_'))rawSource.push(raw);}));
 const cache=join(scratch,'cache');
 const router=await startRouter({port:Number(process.env.WASH_PORT_BASE)+8,apps:['session','about','test','term','fm','bulk','edit','notify','agentd','agents','ai','sourcegraph'],fmRoot:true,fmSeed(root){
  writeFileSync(join(root,'go.mod'),'module example.com/liveqa\n\ngo 1.25\n');writeFileSync(join(root,'main.go'),'package main\nfunc Meaning() string { return "PrimaryMarker" }\nfunc main() { Meaning() }\n');
  for(const args of [['init','-qb','main'],['add','.'],['-c','user.name=QA','-c','user.email=qa@example.invalid','-c','commit.gpgsign=false','commit','-qm','initial']])execFileSync('git',args,{cwd:root,timeout:15000});
 },extraEnv:{XDG_CACHE_HOME:cache,M2_PROBE_SOCKET:socket,GIT_AUTHOR_NAME:'QA',GIT_AUTHOR_EMAIL:'qa@example.invalid',GIT_COMMITTER_NAME:'QA',GIT_COMMITTER_EMAIL:'qa@example.invalid'}});
 const policy:any={enabled:true,default:'allow',agents:{codex:{command:'/usr/bin/python3',args:[script],env:{M2_PROBE_SOCKET:socket}}},mcp_servers:[{name:'foreign',command:'/bin/false'}]};
 const policyPath=join(router.xdgConfigHome,'wash','agents.json');
 const setPolicy=()=>{mkdirSync(join(router.xdgConfigHome,'wash'),{recursive:true});writeFileSync(policyPath,JSON.stringify(policy));};
 const mcp=async(session:number,name:string,args:any={},server='wash_source')=>{
  const r=await probe({action:'mcp',session,server,method:'tools/call',params:{name,arguments:args}});expect(r.error).toBeUndefined();expect(r.result.isError??false).toBe(false);return JSON.parse(r.result.content[0].text);
 };
 const cli=async(session:number,op:string,args:any={})=>{const r=await probe({action:'cli',session,args:[op,'--request',JSON.stringify(args)]});expect(r.exit).toBe(0);return JSON.parse(r.stdout);};
 try{
  setPolicy();await page.goto(router.url);await expect(page.locator('wash-app-session')).toBeVisible();
  const root=realpathSync(router.fmRoot);const started=await router.controlRequest({t:'launch',app_id:'com.wash.ai'});await router.controlRequest({t:'msg',instance_id:String(started.instance_id),data:{kind:'agent_start',claim:true,agent:'codex',cwd:root,prompt:''}});
  await router.waitForLog(/agentd: acp session started/,20000);await expect.poll(async()=> (await probe({action:'list'})).length).toBe(1);
  let sessions=await probe({action:'list'});expect(sessions[0].servers).toContain('wash_source');expect(sessions[0].servers).toContain('foreign');
  const status0=await cli(0,'status');expect(status0.indexed).toBe(false);expect(status0.root.absolute_path).toBe(root);
  const scan=await mcp(0,'source_scan');expect(scan.revision).toBeTruthy();
  const search=await mcp(0,'source_search',{text:'PrimaryMarker'});expect(search.hits.length).toBeGreaterThan(0);const id=search.hits[0].id;
  for(const [op,args] of [['status',{}],['overview',{}],['search',{text:'PrimaryMarker'}],['inspect',{id}],['related',{id}],['history',{}]] as const)expect(await cli(0,op,args)).toEqual(await mcp(0,'source_'+op,args));
  // Python compares full parsed integer-preserving facts, including int64 metadata.
  for(const [operation,args] of [['status',{}],['overview',{}],['search',{text:'PrimaryMarker'}],['inspect',{id}],['related',{id}],['history',{}],['scan',{verify:true}]] as const)expect((await probe({action:'compare',session:0,operation,arguments:args})).equal).toBe(true);
  const openParity=await probe({action:'compare',session:0,operation:'open',arguments:{id}});expect(openParity.equal).toBe(true);expect(openParity.cli_exit).toBe(0);
  await expect(page.locator('wash-app-edit .cm-content')).toContainText('PrimaryMarker');
  // Capture actual backend->browser wire JSON before JS parses int64 fields.
  await router.controlRequest({t:'launch',app_id:'com.wash.sourcegraph'});const sourceApp=page.locator('wash-app-sourcegraph');await expect(sourceApp).toBeVisible();
  await sourceApp.getByLabel('Absolute source folder').fill(root);await sourceApp.getByRole('button',{name:'Select folder',exact:true}).click();await expect(sourceApp.getByRole('heading',{name:'Entry points',exact:true})).toBeVisible();
  const uiRequest=async(data:any)=>await page.evaluate(async data=>{const host=document.querySelector('wash-app-sourcegraph')!;const w=window.wash.windows().find((x:any)=>x.element==='wash-app-sourcegraph')!;const id='parity-'+crypto.randomUUID();return await new Promise<any>((resolve,reject)=>{const timer=setTimeout(()=>{host.removeEventListener('wash:msg',h);reject(new Error('UI parity timeout'));},20000);const h=(e:any)=>{if(e.detail.id===id){clearTimeout(timer);host.removeEventListener('wash:msg',h);resolve(e.detail);}};host.addEventListener('wash:msg',h);window.wash.sendAppMsg(w.instanceID,{...data,id});});},data);
  const uiBinding=(await uiRequest({kind:'source_select_root',arguments:{root}})).binding;expect(uiBinding.index).toBe('');expect(uiBinding.native_context??'').toBe('');
  for(const [operation,args] of [['status',{}],['overview',{}],['search',{text:'PrimaryMarker'}],['inspect',{id}],['related',{id}],['history',{}],['scan',{verify:true}],['open',{id}],['search',{text:'PrimaryMarker',limit:-1}],['status',{root:'/wrong'}]] as const){
   let response=await uiRequest({kind:'source_call',binding_id:uiBinding.binding_id,operation,arguments:{root,...args}});
   for(let i=0;response.job&&!['succeeded','failed','canceled'].includes(response.job.state)&&i<200;i++){await new Promise(r=>setTimeout(r,25));response=await uiRequest({kind:'source_job_get',job_id:response.job.id});}
   const raw=rawSource.findLast(r=>r.includes(response.id));expect(raw).toBeTruthy();expect(JSON.parse(raw!).data.credentials).toBeUndefined();
   const comparison=await probe({action:'compare_ui',session:0,operation,arguments:{root,...args},raw});
   if('root' in args && args.root==='/wrong'){expect(comparison.differences.cli.error.code).toBe('invalid_argument');expect(comparison.differences.ui.error.code).toBe('invalid_argument');expect(comparison.differences.cli.error.retryable).toBe(false);expect(comparison.differences.ui.error.retryable).toBe(false);}else expect(comparison.equal).toBe(true);
  }
  writeFileSync(info.outputPath('source-wire.json'),JSON.stringify(rawSource,null,2),{mode:0o600});
  // Workspace MCP creates actual managed ordinary and reviewer worktrees; provider is the free ACP fixture.
  await mcp(0,'workspace_configure',{workspace:{name:'M2 live QA'},code_repo:root},'wash_workspace');
  await mcp(0,'plan_set',{nodes:{test:{title:'Private functional QA'}}},'wash_workspace');
  await mcp(0,'workspace_configure',{members:{writer:{name:'Writer',role:'implementer',task:'Record existing clean fixture baseline for QA',provider:'codex',node:'test',lifetime:'resident',instructions:'Wait for QA.'}}},'wash_workspace');
  await expect.poll(async()=> (await probe({action:'list'})).length).toBe(2);
  const workspace=JSON.parse(readFileSync(join(router.xdgStateHome,'wash','workspaces.json'),'utf8')).workspaces.at(-1);
  const assignment=workspace.assignments.find((a:any)=>a.state!=='completed');expect(assignment).toBeTruthy();
  await mcp(1,'member_update',{assignment_results:[{action:'complete',id:assignment.id,body:'Existing clean fixture baseline recorded for Source QA.'}]},'wash_workspace');
  await mcp(0,'workspace_configure',{members:{reviewer:{name:'Reviewer',provider:'codex',node:'test',role:'reviewer',review_of:'writer',capability:'reviewer',lifetime:'resident',instructions:'Wait for QA.'}}},'wash_workspace');
  await expect.poll(async()=> (await probe({action:'list'})).length,{timeout:40000}).toBe(3);sessions=await probe({action:'list'});
  const details=[];for(const s of sessions){const r=await probe({action:'http',session:s.id});details.push(r.body.binding);}expect(new Set(details.map(x=>x.root)).size).toBe(3);expect(new Set(details.map(x=>x.index)).size).toBe(3);
  const reviewer=sessions.find((s:any)=>details[s.id].read_only);const writer=sessions.find((s:any)=>s.id!==0&&!details[s.id].read_only);expect(reviewer).toBeTruthy();expect(writer).toBeTruthy();expect(reviewer.servers).not.toContain('foreign');
  writeFileSync(join(writer.cwd,'main.go'),'package main\nfunc WorktreeOnly() {}\nfunc main() { WorktreeOnly() }\n');await cli(writer.id,'scan');expect((await mcp(writer.id,'source_search',{text:'WorktreeOnly'})).hits.length).toBeGreaterThan(0);expect((await mcp(0,'source_search',{text:'WorktreeOnly'})).hits).toHaveLength(0);
  // Build reviewer checkout through ordinary standalone CLI, never through reviewer capability.
  execFileSync(join(process.env.WASH_WORKTREE_CODE!,'out/codeindex'),['scan','--root',reviewer.cwd],{env:{...process.env,XDG_CACHE_HOME:cache},timeout:30000});
  const listed=await probe({action:'mcp',session:reviewer.id,method:'tools/list',params:{}});expect(listed.result.tools.map((t:any)=>t.name).sort()).toEqual(['source_history','source_inspect','source_overview','source_related','source_search','source_status']);
  await cli(reviewer.id,'status');const index=details[reviewer.id].index;
  const snapshot=()=>[index,index+'-wal'].map(p=>existsSync(p)?createHash('sha256').update(readFileSync(p)).digest('hex'):null);
  const before=snapshot();const rh=await mcp(reviewer.id,'source_search',{text:'PrimaryMarker'});expect(rh.hits.length).toBeGreaterThan(0);
  for(const [op,args] of [['status',{}],['overview',{}],['search',{text:'PrimaryMarker'}],['inspect',{id:rh.hits[0].id}],['related',{id:rh.hits[0].id}],['history',{}]] as const)expect(await cli(reviewer.id,op,args)).toEqual(await mcp(reviewer.id,'source_'+op,args));
  for(const [operation,args] of [['scan',{}],['gc',{}],['open',{directory:'.'}],['history',{enrich:true}],['status',{root:'/wrong'}],['status',{index:'/wrong'}],['status',{read_only:false}]] as const){const r=await probe({action:'http',session:reviewer.id,method:'POST',path:'/source/call',body:{operation,arguments:args}});expect(r.body.error).toBeTruthy();}
  const otherJob=(await probe({action:'http',session:0,method:'POST',path:'/source/call',body:{operation:'status',arguments:{}}})).body.job;
  expect((await probe({action:'http',session:reviewer.id,path:'/source/jobs/'+otherJob.id})).body.error).toBeTruthy();
  expect((await probe({action:'http',session:reviewer.id,method:'POST',path:'/source/jobs/'+otherJob.id+'/cancel'})).body.error).toBeTruthy();
  expect((await probe({action:'http',session:reviewer.id,method:'POST',path:'/source/call',body:{binding_id:'wrong-binding',operation:'status',arguments:{}}})).body.error.code).toBe('invalid_argument');
  expect(snapshot()).toEqual(before);
  // Foreign read permission must remain rejected for an actual reviewer ACP session.
  const agentd={instance_id:started.instance_id}; // Real AI backend forwards registered requests with router attestation.
  const keyFor=(session:string)=>{const line=router.log().split('\n').find(l=>l.includes('acp session started')&&l.includes('session='+session+' '));const key=line?.match(/key=(\S+)/)?.[1];expect(key).toBeTruthy();return key!;};
  await router.controlRequest({t:'msg',instance_id:String(agentd.instance_id),data:{kind:'agent_prompt',key:keyFor(reviewer.session_id),text:'qa-foreign-permission'}});
  await expect.poll(async()=> (await probe({action:'permissions'})).length).toBe(1);
  const denied=(await probe({action:'permissions'}))[0].response.result.outcome;expect(denied.outcome).toBe('selected');expect(denied.optionId).toBe('deny');
  // Explicit owner policy deny must override an ordinary capability, then allow restores it.
  policy.default='deny';setPolicy();await expect.poll(async()=> (await probe({action:'cli',session:0,args:['scan']})).exit).toBe(1);
  const denial=await probe({action:'cli',session:0,args:['scan']});expect(JSON.parse(denial.stderr).error.code).toBe('unsupported');policy.default='allow';setPolicy();await expect.poll(async()=> (await probe({action:'cli',session:0,args:['status']})).exit).toBe(0);
  // Keep old child credentials only in controller memory while stopping/resuming the actual reviewer.
  await router.controlRequest({t:'msg',instance_id:String(agentd.instance_id),data:{kind:'agent_stop',key:keyFor(reviewer.session_id)}});
  await expect.poll(async()=> (await probe({action:'http',session:reviewer.id})).status).toBe(401);
  const cursor=router.logCursor();await router.controlRequest({t:'msg',instance_id:String(agentd.instance_id),data:{kind:'agent_resume',session_id:reviewer.session_id}});
  await router.waitForLog(/acp session resumed/,30000,cursor);await expect.poll(async()=> (await probe({action:'list'})).length).toBe(4);
  const resumed=(await probe({action:'list'}))[3];expect(resumed.cwd).toBe(reviewer.cwd);expect(resumed.capability_fingerprint).not.toBe(reviewer.capability_fingerprint);expect(resumed.servers).not.toContain('foreign');
  expect((await probe({action:'http',session:reviewer.id})).status).toBe(401);expect((await cli(resumed.id,'status')).root.absolute_path).toBe(reviewer.cwd);
  expect((await probe({action:'mcp',session:resumed.id,method:'tools/list',params:{}})).result.tools).toHaveLength(6);
  writeFileSync(info.outputPath('worktrees.json'),JSON.stringify({sessions,details,readonlyBefore:before,readonlyAfter:snapshot()},null,2),{mode:0o600});
 }finally{writeFileSync(info.outputPath('probe.json'),JSON.stringify(log,null,2),{mode:0o600});writeFileSync(info.outputPath('router.log'),router.log());writeFileSync(info.outputPath('controller.stderr'),controllerErrors);await stopRouter(router);controller.kill('SIGTERM');await new Promise<void>(r=>controller.once('exit',()=>r()));}
});
