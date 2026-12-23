import { render, fireEvent, cleanup, waitFor, screen } from '@solidjs/testing-library';
import { afterEach, describe, it, expect, vi } from 'vitest';
import { App } from './view';
import type { WireSDKRequest, WireSDKResponse, WireJob } from './generated/source';
vi.mock('@wash/ui', async (original) => {
    const actual = await original<typeof import('@wash/ui')>();
    return {...actual,
        Terminal: () => <div data-testid="terminal-widget"/>,
        FilePicker: (props: any) => { let path=''; return <div><input aria-label="Folder path" onInput={e=>path=e.currentTarget.value}/><button onClick={()=>props.onConfirm(path)}>Choose folder</button></div>; }
    };
});
function chooseFolder(r: ReturnType<typeof render>, root: string) {
    fireEvent.click(r.container.querySelector('.context .folder')!);
    fireEvent.input(r.getByLabelText('Folder path'), {target:{value:root}});
    fireEvent.click(r.getByText('Choose folder'));
}
afterEach(cleanup);

function rejoinFixture(respond: (m: WireSDKRequest) => Partial<WireSDKResponse> | null | undefined) {
    const sent: WireSDKRequest[] = [], host = document.createElement('div');
    const deliver = (m: WireSDKRequest, reply: Partial<WireSDKResponse>) => host.dispatchEvent(new CustomEvent('wash:msg', { detail: { kind: m.kind + '_ok', id: m.id, ...reply } }));
    (window as any).wash = { sendAppMsg: (_i: string, m: WireSDKRequest) => {
        sent.push(m);
        let reply = respond(m);
        if (reply === null) return;
        if (reply === undefined) {
            if (m.kind === 'source_select_root') { const root = (m.arguments as {root:string}).root; reply = {binding: {binding_id:root,root} as any}; }
            else if (m.kind === 'source_binding_get' || m.kind === 'source_subscribe') reply = {};
            else if (m.kind === 'source_call' && m.operation === 'status') reply = {job: {id:'status',binding_id:m.binding_id!,operation:'status',state:'succeeded',sequence:1,started_at:'now',result:{indexed:false}}};
            else return;
        }
        queueMicrotask(() => deliver(m, reply!));
    } };
    const r = render(() => <App instance="window" host={host}/>);
    const choose = (root: string) => chooseFolder(r, root);
    return {sent,host,r,choose,deliver};
}

it('keeps blank searches local across tab changes, form submissions and restore', async () => {
    const f = rejoinFixture(m => {
        if (m.kind !== 'source_call') return;
        const result = m.operation === 'status' ? { indexed: true } : { components: [], entry_points: [] };
        return { job: {id: m.id!, binding_id: '/repo', operation:m.operation!, state:'succeeded', sequence:1, started_at:'now', result} };
    });
    f.choose('/repo');
    await waitFor(() => expect(f.r.getByText('Entry points')).toBeTruthy());
    fireEvent.click(f.r.getByRole('tab', {name:'Search'}));
    const field = f.r.getByLabelText('Search source');
    fireEvent.input(field, {target:{value:'  '}});
    expect(f.r.getByRole('button', {name:'Search'}).hasAttribute('disabled')).toBe(true);
    fireEvent.submit(field.closest('form')!);
    f.host.dispatchEvent(new CustomEvent('wash:state', {detail: {root:'/repo', binding:'/repo', view:'search', query:'', selection:'', jobID:''}}));
    await waitFor(() => expect(f.sent.filter(m => m.operation === 'status')).toHaveLength(2));
    expect(f.sent.some(m => m.operation === 'search')).toBe(false);
    expect(f.r.queryByRole('alert')).toBeNull();
});

it('refreshes a published revision once and replaces stale pages without replaying actions', async () => {
    let revision = 'one';
    const f = rejoinFixture(m => {
        if (m.kind !== 'source_call') return;
        if (m.operation === 'search' && (m.arguments as any).cursor) {
            revision = 'two';
            return {error:{code:'stale_revision',message:'changed',current_revision:revision,retryable:false}};
        }
        const result = m.operation === 'status' ? {revision,indexed:true} :
            m.operation === 'overview' ? {revision,components:[],entry_points:[]} :
            m.operation === 'inspect' ? {revision,definition:{name:'function-'+revision}} :
            {revision,next_cursor:'more',hits:[{id:'same',location:{path:revision+'.go'}}]};
        return {job:{id:m.id!,binding_id:'/repo',operation:m.operation!,state:'succeeded',sequence:1,started_at:'now',result}};
    });
    f.choose('/repo');
    await waitFor(()=>expect(f.r.getByText('Entry points')).toBeTruthy());
    fireEvent.click(f.r.getByRole('tab',{name:'Search'}));
    const field=f.r.getByLabelText('Search source');
    fireEvent.input(field,{target:{value:'needle'}});
    fireEvent.submit(field.closest('form')!);
    fireEvent.click(await f.r.findByText('one.go'));
    await f.r.findByText('function-one');
    fireEvent.click(f.r.getByText('More results'));
    await f.r.findByText('function-two');
    expect(f.r.queryByText('one.go')).toBeNull();
    expect(f.r.getByText('two.go')).toBeTruthy();
    revision = 'three';
    const push = (job:Partial<WireJob>)=>f.host.dispatchEvent(new CustomEvent('wash:msg',{detail:{
        kind:'source_job',job:{binding_id:'/repo',sequence:2,state:'succeeded',...job}}}));
    push({id:'history-read',operation:'history',result:{revision}});
    push({id:'other',operation:'scan',binding_id:'/other',revision});
    expect(f.sent.filter(m=>m.operation==='status')).toHaveLength(2);
    push({id:'published',operation:'scan',revision});
    push({id:'published',operation:'scan',revision});
    await f.r.findByText('function-three');
    expect(f.r.getByText('three.go')).toBeTruthy();
    expect(f.sent.filter(m=>m.operation==='status')).toHaveLength(3);
    expect(f.sent.filter(m=>m.operation==='search').at(-1)?.arguments).toEqual({root:'/repo',text:'needle',limit:40,mode:'all'});
    expect(f.sent.some(m=>m.operation==='scan'||m.operation==='open')).toBe(false);
    expect(f.r.queryByRole('alert')).toBeNull();
});

it('keeps routine opens quiet while explaining changed and missing files', async () => {
    let state = 'opened_stale';
    const f = rejoinFixture(m => {
        if (m.kind !== 'source_call') return;
        const result = m.operation === 'status' ? {indexed:true} :
            m.operation === 'overview' ? {components:[{id:'c',name:'Component'}]} :
            {state,location:{path:'main.go'},definition:{name:'main'}};
        return {job:{id:m.id!,binding_id:'/repo',operation:m.operation!,state:'succeeded',sequence:1,started_at:'now',result}};
    });
    f.choose('/repo');
    fireEvent.click(await f.r.findByText('Component'));
    const open = await f.r.findByText('Open in Wash');
    fireEvent.click(open);
    await f.r.findByText(/changed since indexing/);
    state = 'missing_target';
    fireEvent.click(open);
    await f.r.findByText(/no longer available/);
    state = 'opened';
    fireEvent.click(open);
    await waitFor(()=>expect(f.r.queryByText(/no longer available/)).toBeNull());
    expect(f.r.container.textContent).not.toContain('opened:');
});

it('can still open the index when a saved job has expired', async () => {
    const f = rejoinFixture(m => {
        if (m.kind === 'source_job_get') return {error:{code:'invalid_argument',message:'job unavailable or expired',retryable:false}};
        if (m.kind !== 'source_call') return;
        const result = m.operation === 'status' ? {indexed:true} : {components:[],entry_points:[]};
        return {job:{id:m.id!,binding_id:'/repo',operation:m.operation!,state:'succeeded',sequence:1,started_at:'now',result}};
    });
    f.host.dispatchEvent(new CustomEvent('wash:state', {detail: {root:'/repo', binding:'/repo', view:'overview', query:'', selection:'', jobID:'expired'}}));
    await waitFor(() => expect(f.r.getByText('Entry points')).toBeTruthy());
    expect(f.sent.some(m => m.operation === 'scan')).toBe(false);
    expect(f.r.queryByRole('alert')).toBeNull();
});

it('reports a search failure separately from the last successful scan', async () => {
    const f = rejoinFixture(m => {
        if (m.kind === 'source_job_get') return {job:{id:'scan', operation:'scan', binding_id:'/repo', state:'succeeded', sequence:2, started_at:'now', progress:{phase:'Publishing index'}}};
        if (m.operation === 'search') return {error:{code:'io_failure',message:'Read failed',retryable:false}};
        if (m.operation === 'status') return {job:{id:'status', operation:'status', binding_id:'/repo', state:'succeeded', sequence:2, started_at:'now', result:{indexed:true}}};
    });
    f.host.dispatchEvent(new CustomEvent('wash:state', {detail: {root:'/repo', binding:'/repo', view:'search', query:'', selection:'', jobID:'scan'}}));
    await waitFor(() => expect(f.r.getByLabelText('Search source')).toBeTruthy());
    fireEvent.input(f.r.getByLabelText('Search source'), {target:{value:'needle'}});
    fireEvent.click(f.r.getByRole('button', {name:'Search'}));
    await waitFor(() => expect(f.r.getByRole('alert').textContent).toContain('Search failed.'));
    expect(f.r.getByText('Complete')).toBeTruthy();
    fireEvent.click(f.r.getByText('View log'));
    expect(f.r.getByRole('log').textContent).toContain('Search — io_failure: Read failed');
    expect(f.r.getByRole('log').textContent).not.toContain('Publishing index');
});

it('joins busy owned jobs without resubmitting and retains newer terminal events', async () => {
    let pendingGet: WireSDKRequest | undefined;
    const running: WireJob = {id:'active',binding_id:'/repo',operation:'scan',state:'running',sequence:1,started_at:'now'};
    const f = rejoinFixture(m => {
        if (m.operation === 'scan') return {error:{code:'busy',message:'executor at capacity',retryable:true},active_job_id:'active'};
        if (m.kind === 'source_job_get') { pendingGet = m; return null; }
    });
    f.choose('/repo');
    await waitFor(() => expect(f.r.getByText('This folder has no index yet')).toBeTruthy());
    fireEvent.click(f.r.getByText('Index folder'));
    await waitFor(() => expect(pendingGet).toBeDefined());
    f.host.dispatchEvent(new CustomEvent('wash:msg', {detail:{kind:'source_job',job:{...running,state:'succeeded',sequence:2}}}));
    f.deliver(pendingGet!, {job:running});
    await waitFor(() => expect(f.r.getByText('Complete')).toBeTruthy());
    expect(f.r.queryByText('Cancel job')).toBeNull();
    expect(f.sent.filter(m => m.operation === 'scan')).toHaveLength(1);
    expect(f.sent.some(m => m.kind === 'source_job_cancel')).toBe(false);
});

it('ignores old job and reconnect responses after changing folders', async () => {
    let oldGet: WireSDKRequest | undefined, oldRecover: WireSDKRequest | undefined;
    let deferRecover = false;
    const f = rejoinFixture(m => {
        if (m.kind === 'source_select_root' && deferRecover && (m.arguments as any).root === '/old') {oldRecover=m; return null;}
        if (m.kind === 'source_binding_get' && m.binding_id === '/old') return {active_job_id:'old-job'};
        if (m.kind === 'source_job_get') {oldGet=m; return null;}
    });
    f.choose('/old');
    await waitFor(() => expect(oldGet).toBeDefined());
    deferRecover = true;
    f.host.dispatchEvent(new CustomEvent('wash:reconnected'));
    await waitFor(() => expect(oldRecover).toBeDefined());
    f.choose('/new');
    await waitFor(() => expect(f.r.getByText('This folder has no index yet')).toBeTruthy());
    f.deliver(oldGet!, {job:{id:'old-job',binding_id:'/old',operation:'scan',state:'running',sequence:1,started_at:'now'}});
    f.deliver(oldRecover!, {binding:{binding_id:'/old',root:'/old'} as any});
    await new Promise(resolve => setTimeout(resolve, 0));
    expect(f.r.queryByText('Cancel job')).toBeNull();
    expect(f.r.container.querySelector('[data-testid=source-status]')?.textContent).toContain('/new');
    expect(f.r.container.querySelector('[data-testid=source-status]')?.textContent).not.toContain('old-job');
    expect(f.sent.filter(m => m.operation === 'status').every(m => m.binding_id === '/new')).toBe(true);
});

it('refuses discovery responses for a different binding', async () => {
    const f = rejoinFixture(m => {
        if (m.kind === 'source_binding_get') return {active_job_id:'foreign'};
        if (m.kind === 'source_job_get') return {job:{id:'foreign',binding_id:'/other',operation:'scan',state:'running',sequence:1,started_at:'now'}};
    });
    f.choose('/repo');
    await waitFor(() => expect(f.r.getByRole('alert')).toBeTruthy()); fireEvent.click(f.r.getByText('View log')); expect(f.r.getByRole('log').textContent).toContain('Job does not belong');
    expect(f.r.queryByText('Cancel job')).toBeNull();
    expect(f.sent.some(m => m.kind === 'source_job_cancel' || m.operation === 'scan')).toBe(false);
});

it('discovers an owned running job after a new window selects the same root without replay', async () => {
    const sent: WireSDKRequest[] = [];
    const host = document.createElement('div');
    const running = { id: 'owned-scan', binding_id: 'b', operation: 'scan', state: 'running', sequence: 1, started_at: 'now' };
    (window as any).wash = { sendAppMsg: (_i: string, m: WireSDKRequest) => {
        sent.push(m);
        const reply: any = { kind: m.kind + '_ok', id: m.id };
        if (m.kind === 'source_select_root') reply.binding = { binding_id: 'b', root: '/repo' };
        else if (m.kind === 'source_binding_get') { reply.binding = { binding_id: 'b', root: '/repo' }; reply.active_job_id = running.id; }
        else if (m.kind === 'source_job_get') reply.job = running;
        else if (m.kind === 'source_job_cancel') reply.job = { ...running, state: 'canceled', sequence: 2 };
        else if (m.kind === 'source_call' && m.operation === 'status') reply.job = { id: 'status', binding_id: 'b', operation: 'status', state: 'succeeded', sequence: 1, started_at: 'now', result: { indexed: false } };
        else if (m.kind !== 'source_subscribe') return;
        queueMicrotask(() => host.dispatchEvent(new CustomEvent('wash:msg', { detail: reply })));
    } };
    const r = render(() => <App instance="new-window" host={host}/>);
    chooseFolder(r, '/repo');
    await waitFor(() => expect(r.getByText('Cancel job').hasAttribute('disabled')).toBe(false));
    expect(sent.find(m => m.kind === 'source_job_get')?.job_id).toBe('owned-scan');
    expect(sent.some(m => m.operation === 'scan' || (m.arguments as any)?.enrich)).toBe(false);
    fireEvent.click(r.getByText('Cancel job'));
    await waitFor(() => expect(sent.find(m => m.kind === 'source_job_cancel')?.job_id).toBe('owned-scan'));
    await waitFor(() => expect(r.queryByText('Cancel job')).toBeNull());
});

describe('Source window actions', () => {
    it('mounts without scan/history enrichment and renders typed native failures', async () => {
        const sent: WireSDKRequest[] = [];
        const host = document.createElement('div');
        (window as any).wash = { sendAppMsg: (_i: string, m: WireSDKRequest) => sent.push(m) };
        const r = render(() => <App instance="i" host={host}/>);
        expect(sent).toEqual([{ kind: 'source_window_ready' }]);
        chooseFolder(r, '/repo');
        const request = sent.find(x => x.kind === 'source_select_root')!;
        expect(request.arguments).toEqual({ root: '/repo' });
        expect(request.provision).toBeUndefined();
        host.dispatchEvent(new CustomEvent('wash:msg', { detail: { kind: 'source_select_root_ok', id: request.id, error: { code: 'unsupported', message: 'Native path has invalid UTF-8', retryable: false } } }));
        await waitFor(() => expect(r.getByRole('alert')).toBeTruthy()); fireEvent.click(r.getByText('View log')); expect(r.getByRole('log').textContent).toContain('unsupported: Native path has invalid UTF-8');
        expect(sent.some(x => x.operation === 'scan' || (x.arguments as any)?.enrich === true)).toBe(false);
    });
    it('restores job and issues explicit cancel without replaying scan', async () => {
        const sent: WireSDKRequest[] = [];
        const host = document.createElement('div');
        (window as any).wash = { sendAppMsg: (_i: string, m: WireSDKRequest) => { sent.push(m); if (['source_select_root', 'source_binding_get', 'source_subscribe'].includes(m.kind))
                queueMicrotask(() => host.dispatchEvent(new CustomEvent('wash:msg', { detail: { kind: m.kind + '_ok', id: m.id, binding: { binding_id: 'b', root: '/repo' } } }))); } };
        const r = render(() => <App instance="i" host={host}/>);
        host.dispatchEvent(new CustomEvent('wash:state', { detail: { root: '/repo', binding: 'b', view: 'overview', query: 'q', selection: '', jobID: 'j1' } }));
        await waitFor(() => expect(sent.some(x => x.kind === 'source_job_get')).toBe(true));
        const get = sent.find(x => x.kind === 'source_job_get')!;
        expect(get.job_id).toBe('j1');
        host.dispatchEvent(new CustomEvent('wash:msg', { detail: { kind: 'source_job_get_ok', id: get.id, job: { id: 'j1', binding_id: 'b', operation: 'scan', state: 'running', sequence: 1, started_at: 'now' } } }));
        await waitFor(() => expect(r.getByText('Cancel job').hasAttribute('disabled')).toBe(false));
        fireEvent.click(r.getByText('Cancel job'));
        expect(sent.find(x => x.kind === 'source_job_cancel')).toMatchObject({ job_id: 'j1' });
        host.dispatchEvent(new CustomEvent('wash:reconnected'));
        await waitFor(() => expect(sent.filter(x => x.kind === 'source_job_get')).toHaveLength(2));
        expect(sent.some(x => x.operation === 'scan')).toBe(false);
    });
});

it('renders evidence and maps explicit native links and history controls',async()=>{
 const sent:WireSDKRequest[]=[];const host=document.createElement('div');let serial=0;
 const meta={root:{id:'root',host:'local',absolute_path:'/repo'},revision:'r1',coverage:[],diagnostics:[],truncated:false};
 (window as any).wash={sendAppMsg:(_i:string,m:WireSDKRequest)=>{
  sent.push(m);let reply:any={kind:m.kind+'_ok',id:m.id};
  if(m.kind==='source_select_root'||m.kind==='source_binding_get') reply.binding={binding_id:'b',root:'/repo'};
  else if(m.kind==='source_call') {
   let result:any=meta;
   if(m.operation==='status')result={...meta,indexed:true,freshness:'unknown'};
   if(m.operation==='overview')result={...meta,components:[{id:'component',name:'Core',kind:'module',files:['file'],evidence:[]}],entry_points:[]};
   if(m.operation==='inspect')result={...meta,definition:{name:'main'},location:{root:meta.root,path:{base64:btoa('src/\xff.go')},content:'hash'},excerpt:{base64:'/w=='}};
   if(m.operation==='open')result={...meta,state:'opened',location:{root:meta.root,path:'.'}};
   if(m.operation==='history')result={...meta,commits:[],changes:[],history_coverage:{complete:false,shallow:true,bounded:true,refs:[],missing_objects:[]}};
   reply.job={id:`j${++serial}`,binding_id:'b',operation:m.operation,state:'succeeded',sequence:1,started_at:'now',result};
  }else if(m.kind!=='source_subscribe')return;
  queueMicrotask(()=>host.dispatchEvent(new CustomEvent('wash:msg',{detail:reply})));
 }};
 const r=render(()=><App instance="i" host={host}/>);
 chooseFolder(r, '/repo');
 await waitFor(()=>expect(r.getByText('Core')).toBeTruthy());fireEvent.click(r.getByText('Core'));
 await waitFor(()=>expect(r.getByText('base64:/w==')).toBeTruthy());
 expect(sent.find(x=>x.operation==='inspect')?.arguments).toEqual({root:'/repo',revision:'r1',id:'component',max_bytes:8192,context_lines:3,navigation:true});
 expect(sent.some(x=>x.operation==='open')).toBe(false);
 fireEvent.click(r.getByText('Open in Wash'));await waitFor(()=>expect(sent.find(x=>x.operation==='open')?.arguments).toEqual({root:'/repo',revision:'r1',id:'component'}));
 fireEvent.click(r.getByTestId('source-menu-file')); await waitFor(()=>expect(document.body.textContent).toContain('Open folder in Files')); fireEvent.click(screen.getByText('Open folder in Files')); expect(sent.filter(x=>x.operation==='open')[1].arguments).toEqual({root:'/repo',revision:'r1',directory:'.'});
 fireEvent.click(r.getByText('History'));await waitFor(()=>expect(r.getByText('No cached commits.')).toBeTruthy());
 expect(sent.filter(x=>x.operation==='history')[0].arguments).toEqual({root:'/repo',limit:40,ref:'HEAD',enrich:false});
 fireEvent.click(r.getByText('Load history'));expect(sent.filter(x=>x.operation==='history')[1].arguments).toEqual({root:'/repo',ref:'HEAD',enrich:true,max_commits:100,mode:'merge',limit:40});
 await waitFor(()=>expect(sent.filter(x=>x.operation==='history').map(x=>(x.arguments as any).enrich)).toEqual([false,true,false]));
});

it('ignores unsafe stat metadata, refuses unsafe visible ranges, and sends only exact selectors',async()=>{
 const sent:WireSDKRequest[]=[];const host=document.createElement('div');
 const metadata={root:{id:'root',host:'local',absolute_path:'/repo'},revision:'r1',coverage:[],diagnostics:[],truncated:false};
 const unsafe=JSON.parse('9007199254740993');
 (window as any).wash={sendAppMsg:(_i:string,m:WireSDKRequest)=>{
  sent.push(m);let reply:any={kind:m.kind+'_ok',id:m.id};
  if(m.kind==='source_select_root'||m.kind==='source_binding_get')reply.binding={binding_id:'b',root:'/repo'};
  else if(m.kind==='source_call'){
   let result:any=metadata;
   if(m.operation==='status')result={...metadata,indexed:true,freshness:'unknown'};
   if(m.operation==='overview')result={...metadata,components:[{id:'exact-id',name:'Core',files:[]}],entry_points:[]};
   if(m.operation==='inspect')result={...metadata,file:{id:'exact-id',path:'src/a.go',stat:{mtime_ns:unsafe,ctime_ns:unsafe}},location:{root:metadata.root,path:'src/a.go',range:{start:{byte:unsafe,line:1,column:1},end:{byte:unsafe,line:1,column:1}}},excerpt:'indexed source'};
   if(m.operation==='open')result={...metadata,state:'opened',location:{root:metadata.root,path:'src/a.go'}};
   reply.job={id:'job',binding_id:'b',operation:m.operation,state:'succeeded',sequence:1,started_at:'now',result};
  }else if(m.kind!=='source_subscribe')return;
  queueMicrotask(()=>host.dispatchEvent(new CustomEvent('wash:msg',{detail:reply})));
 }};
 const r=render(()=><App instance="i" host={host}/>);
 chooseFolder(r, '/repo');
 await waitFor(()=>expect(r.getByText('Core')).toBeTruthy());fireEvent.click(r.getByText('Core'));
 await waitFor(()=>expect(r.getByText('indexed source')).toBeTruthy());
 expect(r.container.textContent).toContain('unsupported: byte range exceeds exact browser integer range');
 expect(r.container.textContent).not.toContain(String(unsafe));
 fireEvent.click(r.getByText('Open in Wash'));
 expect(sent.find(x=>x.operation==='open')?.arguments).toEqual({root:'/repo',revision:'r1',id:'exact-id'});
 expect(JSON.stringify(sent)).not.toContain('mtime_ns');expect(JSON.stringify(sent)).not.toContain(String(unsafe));
});

it('treats an unindexed folder as an empty state and resolves entry names through Inspect', async () => {
 const sent:WireSDKRequest[]=[];const host=document.createElement('div');let indexed=false;let serial=0;
 const meta={root:{id:'root',host:'local',absolute_path:'/repo'},revision:'r2',
 health:{coverage:'partial',files:4,parsed:3,parse_errors:1,symbols:6,ctags_symbols:2,unsupported:1,skipped:0,text_only:0,binary:0,errors:0,no_calls:['scala'],last_scan:'2026-12-23T00:00:00Z'},
 coverage:[{language:'scala',parsed:3,files:3,parse_errors:1,symbols:6,example:{id:'issue-id',path:'Bad.scala',message:'Recovered syntax error'}}],
 diagnostics:[{severity:'warning',code:'parse_error',message:'Detailed parser recovery note'}],truncated:false};
 (window as any).wash={sendAppMsg:(_i:string,m:WireSDKRequest)=>{
  sent.push(m);let reply:any={kind:m.kind+'_ok',id:m.id};
  if(m.kind==='source_select_root'||m.kind==='source_binding_get')reply.binding={binding_id:'b',root:'/repo'};
  else if(m.kind==='source_call') {
   let result:any=meta;
   if(m.operation==='status')result={...meta,indexed,freshness:'unknown'};
   if(m.operation==='scan'){indexed=true;result={...meta,read:4,reused:0,deleted:0};}
   if(m.operation==='overview')result={...meta,components:[],entry_points:[{definition:'opaque-definition-id',kind:'go-main',condition:'//go:build multicall; build configuration not evaluated; filename build tags=linux && amd64 (go1.26-known-platforms-v1; not evaluated); role=unknown; role_basis=unclassified',provenance:{method:'declared-syntax',version:'overview-v4',evidence:[]}}]};
   if(m.operation==='inspect')result={...meta,definition:{id:'opaque-definition-id',name:'main',kind:'function'},file:{id:'file',path:'cmd/server/main.go'},location:{root:meta.root,path:'cmd/server/main.go'},excerpt:'func main() {}'};
   reply.job={id:`j${++serial}`,binding_id:'b',operation:m.operation,state:'succeeded',sequence:1,started_at:'now',result};
  }else if(m.kind!=='source_subscribe')return;
  queueMicrotask(()=>host.dispatchEvent(new CustomEvent('wash:msg',{detail:reply})));
 }};
 const r=render(()=><App instance="i" host={host}/>);
 chooseFolder(r, '/repo');
 await waitFor(()=>expect(r.getByText('This folder has no index yet')).toBeTruthy());
 expect(sent.some(x=>x.operation==='overview'||x.operation==='scan')).toBe(false);
 fireEvent.click(r.getByText('Index folder'));
 await waitFor(()=>expect(r.getByRole('button',{name:'main'})).toBeTruthy());
 expect(await r.findByText('cmd/server/main.go')).toBeTruthy();
 expect(r.getByText('Go entry point')).toBeTruthy();
 expect(r.getByText('multicall')).toBeTruthy();
 expect(r.getByText('linux && amd64')).toBeTruthy();
 expect(r.container.textContent).not.toMatch(/role=|declared-syntax|go-main|Reload/);
 expect(r.queryByRole('button',{name:'opaque-definition-id'})).toBeNull();
 expect(sent.find(x=>x.operation==='inspect')?.arguments).toMatchObject({id:'opaque-definition-id',revision:'r2'});
 expect(sent.some(x=>x.operation==='open')).toBe(false);
 expect(r.getByText(/Detailed parser recovery note/).closest('details')?.open).toBe(false);
 expect(r.getByText(/Partial parse coverage.*3 of 4 files parsed.*6 symbols.*2 from Universal Ctags/)).toBeTruthy();
 expect(r.getByText(/No call extraction for scala/)).toBeTruthy();
 fireEvent.click(r.getByText('Coverage & diagnostics'));
 fireEvent.click(r.getByText('Bad.scala'));
 await waitFor(()=>expect(sent.some(x=>x.operation==='inspect' && (x.arguments as {id?:string})?.id==='issue-id')).toBe(true));
});
