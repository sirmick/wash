import { test, expect } from '../../../../e2e/node_modules/@playwright/test/index.mjs';
import { startRouter, stopRouter } from '../../../../e2e/fixtures/router';
import { mkdirSync, writeFileSync, readdirSync, readFileSync, mkdtempSync } from 'node:fs';
import { join, resolve } from 'node:path';

test('no Source UI: actual agentd child capability runs attached CLI', async ({page}, info) => {
  const runtime = process.env.WASH_RUNTIME_DIR!;
  const evidence = join(process.env.M2_EVIDENCE_ROOT ?? join(runtime,'final-35c853ab'), 'attached-live-' + (process.env.M2_RUN ?? 'default'));
  mkdirSync(evidence, {recursive:true});
  const router = await startRouter({port:Number(process.env.WASH_PORT_BASE)+1,
    apps:['session','about','test','term','fm','bulk','edit','notify','agentd','agents','ai','sourcegraphd'],
    fmRoot:true, fmSeed(root) {writeFileSync(join(root,'main.go'),'package main\nfunc main() {}\n');},
    extraEnv:{XDG_CACHE_HOME:mkdtempSync('/tmp/m2qa516/attached-cache-'),M2_ACP_PROBE_DIR:evidence,WASH_RUNTIME_DIR:runtime}});
  try {
    mkdirSync(join(router.xdgConfigHome,'wash'),{recursive:true});
    writeFileSync(join(router.xdgConfigHome,'wash','agents.json'),JSON.stringify({enabled:true,default:'allow',agents:{codex:{command:'/usr/bin/python3',args:[resolve('..','design/code-index/qa/wash-integration/acp_attached_probe.py')],env:{M2_ACP_PROBE_DIR:evidence,WASH_RUNTIME_DIR:runtime}}}}));
    await page.goto(router.url);
    await expect(page.locator('wash-app-session')).toBeVisible();
    const started=await router.controlRequest({t:'launch',app_id:'com.wash.ai'});
    await router.controlRequest({t:'msg',instance_id:String(started.instance_id),data:{kind:'agent_start',claim:true,agent:'codex',cwd:router.fmRoot,prompt:'probe attached status'}});
    await expect.poll(()=>readdirSync(evidence).filter(n=>n.startsWith('status-')).length,{timeout:30000}).toBe(1);
    const result=JSON.parse(readFileSync(join(evidence,readdirSync(evidence).find(n=>n.startsWith('status-'))!),'utf8'));
    expect(result.exit).toBe(0);
    expect(JSON.parse(result.stdout).root.absolute_path).toBe(router.fmRoot);
    expect(JSON.parse(result.stdout).indexed).toBe(false);
    await router.waitForLog(/agentd: acp session started/,20000);
    writeFileSync(info.outputPath('context.json'),JSON.stringify({root:router.fmRoot,appsDir:router.appsDir,sourceUIOpened:false,browserOpened:true},null,2));
  } finally {writeFileSync(info.outputPath('router.log'),router.log());await stopRouter(router);}
});
