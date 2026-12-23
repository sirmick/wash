import { render, fireEvent, cleanup, waitFor } from '@solidjs/testing-library';
import { afterEach, describe, it, expect } from 'vitest';
import { App } from './view';
import type { WireSDKRequest } from './generated/source';
afterEach(cleanup);
describe('Source window actions', () => {
    it('mounts without scan/history enrichment and renders typed native failures', async () => {
        const sent: WireSDKRequest[] = [];
        const host = document.createElement('div');
        (window as any).wash = { sendAppMsg: (_i: string, m: WireSDKRequest) => sent.push(m) };
        const r = render(() => <App instance="i" host={host}/>);
        expect(sent).toEqual([{ kind: 'source_window_ready' }]);
        fireEvent.input(r.getByLabelText('Absolute source folder'), { target: { value: '/repo' } });
        fireEvent.click(r.getByText('Select folder'));
        const request = sent.find(x => x.kind === 'source_select_root')!;
        expect(request.arguments).toEqual({ root: '/repo' });
        expect(request.provision).toBeUndefined();
        host.dispatchEvent(new CustomEvent('wash:msg', { detail: { kind: 'source_select_root_ok', id: request.id, error: { code: 'unsupported', message: 'Native path has invalid UTF-8', retryable: false } } }));
        await waitFor(() => expect(r.getByRole('alert').textContent).toContain('unsupported: Native path has invalid UTF-8'));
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
 fireEvent.input(r.getByLabelText('Absolute source folder'),{target:{value:'/repo'}});fireEvent.click(r.getByText('Select folder'));
 await waitFor(()=>expect(r.getByText('Core')).toBeTruthy());fireEvent.click(r.getByText('Core'));
 await waitFor(()=>expect(r.getByText('base64:/w==')).toBeTruthy());
 expect(sent.find(x=>x.operation==='inspect')?.arguments).toEqual({root:'/repo',revision:'r1',id:'component',max_bytes:8192,context_lines:3});
 expect(sent.some(x=>x.operation==='open')).toBe(false);
 fireEvent.click(r.getByText('Open in Wash'));await waitFor(()=>expect(sent.find(x=>x.operation==='open')?.arguments).toEqual({root:'/repo',revision:'r1',id:'component'}));
 fireEvent.click(r.getByText('Open root in Files'));expect(sent.filter(x=>x.operation==='open')[1].arguments).toEqual({root:'/repo',revision:'r1',directory:'.'});
 fireEvent.click(r.getByText('History'));await waitFor(()=>expect(r.getByText('No cached commits.')).toBeTruthy());
 expect(sent.filter(x=>x.operation==='history')[0].arguments).toEqual({root:'/repo',limit:40,ref:'HEAD',enrich:false});
 fireEvent.click(r.getByText('Load history'));expect(sent.filter(x=>x.operation==='history')[1].arguments).toEqual({root:'/repo',ref:'HEAD',enrich:true,max_commits:100,mode:'merge',limit:40});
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
 fireEvent.input(r.getByLabelText('Absolute source folder'),{target:{value:'/repo'}});fireEvent.click(r.getByText('Select folder'));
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
 const meta={root:{id:'root',host:'local',absolute_path:'/repo'},revision:'r2',coverage:[],diagnostics:[{severity:'warning',code:'parse_error',message:'Detailed parser recovery note'}],truncated:false};
 (window as any).wash={sendAppMsg:(_i:string,m:WireSDKRequest)=>{
  sent.push(m);let reply:any={kind:m.kind+'_ok',id:m.id};
  if(m.kind==='source_select_root'||m.kind==='source_binding_get')reply.binding={binding_id:'b',root:'/repo'};
  else if(m.kind==='source_call') {
   let result:any=meta;
   if(m.operation==='status')result={...meta,indexed,freshness:'unknown'};
   if(m.operation==='scan'){indexed=true;result={...meta,read:4,reused:0,deleted:0};}
   if(m.operation==='overview')result={...meta,components:[],entry_points:[{definition:'opaque-definition-id',kind:'go-main',condition:'build configuration not evaluated; role=unknown',provenance:{method:'declared-syntax',version:'v1',evidence:[]}}]};
   if(m.operation==='inspect')result={...meta,definition:{id:'opaque-definition-id',name:'main',kind:'function'},file:{id:'file',path:'cmd/server/main.go'},location:{root:meta.root,path:'cmd/server/main.go'},excerpt:'func main() {}'};
   reply.job={id:`j${++serial}`,binding_id:'b',operation:m.operation,state:'succeeded',sequence:1,started_at:'now',result};
  }else if(m.kind!=='source_subscribe')return;
  queueMicrotask(()=>host.dispatchEvent(new CustomEvent('wash:msg',{detail:reply})));
 }};
 const r=render(()=><App instance="i" host={host}/>);
 fireEvent.input(r.getByLabelText('Absolute source folder'),{target:{value:'/repo'}});fireEvent.click(r.getByText('Select folder'));
 await waitFor(()=>expect(r.getByText('This folder has no index yet')).toBeTruthy());
 expect(sent.some(x=>x.operation==='overview'||x.operation==='scan')).toBe(false);
 fireEvent.click(r.getByText('Build index'));
 await waitFor(()=>expect(r.getByRole('button',{name:'main'})).toBeTruthy());
 expect(r.getByText('cmd/server/main.go')).toBeTruthy();
 expect(r.queryByRole('button',{name:'opaque-definition-id'})).toBeNull();
 expect(sent.find(x=>x.operation==='inspect')?.arguments).toMatchObject({id:'opaque-definition-id',revision:'r2'});
 expect(sent.some(x=>x.operation==='open')).toBe(false);
 expect(r.getByText(/Detailed parser recovery note/).closest('details')?.open).toBe(false);
});
