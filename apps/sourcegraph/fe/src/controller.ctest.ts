import { describe, it, expect, vi } from 'vitest';
import { Client, Pages, display, snippet, ancestors, terminal } from './controller';
import type { WireSDKRequest, WireJob } from './generated/source';
const job = (fields: Partial<WireJob> = {}): WireJob => ({ id: 'j1', binding_id: 'b', operation: 'search', state: 'succeeded', sequence: 1, started_at: 'now', ...fields });
describe('source transport and revision isolation', () => {
    it('preserves tagged bytes and ancestor selectors losslessly', () => { const p = { base64: btoa('a/\xff/file') }; expect(display(p)).toBe(`base64:${p.base64}`); expect(ancestors(p)).toEqual(['.', { base64: btoa('a') }, { base64: btoa('a/\xff') }]); expect(display('a\nb')).toBe('a\\nb'); });
    it('maps calls exactly, ignores unrelated replies and retains canonical errors', async () => { let sent!: WireSDKRequest; const c = new Client(m => sent = m, () => { }); const p = c.call('b', 'open', { root: '/repo', directory: { base64: '/w==' } }); expect(sent.operation).toBe('open'); expect(sent.arguments).toEqual({ root: '/repo', directory: { base64: '/w==' } }); c.receive({ kind: 'source_call_ok', id: 'wrong', job: job() }); const e = { code: 'unsupported', message: 'invalid UTF-8 native path', retryable: false }; c.receive({ kind: 'source_call_ok', id: sent.id, job: job({ state: 'failed', error: e }) }); await expect(p).rejects.toEqual(e); c.dispose(); });
    it('retains original filters/root/revision/cursor and rejects stale pages', async () => { const call = vi.fn().mockResolvedValueOnce({ revision: 'r1', next_cursor: 'opaque', hits: [{ id: 'one' }] }).mockRejectedValueOnce({ code: 'stale_revision', current_revision: 'r2' }); const p = new Pages('search', 'b', { root: '/repo', text: 'literal*', limit: 40 }); await p.load({ call } as any); await expect(p.load({ call } as any, true)).rejects.toMatchObject({ code: 'stale_revision' }); expect(call.mock.calls[1]).toEqual(['b', 'search', { root: '/repo', text: 'literal*', limit: 40, revision: 'r1', cursor: 'opaque' }]); expect(p.result?.hits).toEqual([{ id: 'one' }]); expect(p.stale).toBe(true); expect(await p.load({ call } as any, true)).toBe(false); });
    it('discards stale async responses after switching filters', async () => { let resolve!: (v: unknown) => void; const p = new Pages('overview', 'b', { root: '/repo' }); const load = p.load({ call: () => new Promise(r => resolve = r) } as any); p.invalidate(); resolve({ revision: 'old', components: [] }); expect(await load).toBe(false); expect(p.result).toBeUndefined(); });
    it('polls existing jobs without replay and detaches without cancellation', async () => { vi.useFakeTimers(); const sent: WireSDKRequest[] = []; const seen: WireJob[] = []; const c = new Client(m => sent.push(m), j => seen.push(j)); const result = c.call('b', 'scan', { root: '/repo', verify: true }); c.receive({ kind: 'source_call_ok', id: sent[0].id, job: job({ state: 'running', operation: 'scan' }) }); await vi.advanceTimersByTimeAsync(350); expect(sent[1]).toMatchObject({ kind: 'source_job_get', job_id: 'j1' }); c.receive({ kind: 'source_job_get_ok', id: sent[1].id, job: job({ operation: 'scan', result: { revision: 'r1' } }) }); await expect(result).resolves.toEqual({ revision: 'r1' }); c.dispose(); expect(sent.filter(m => m.kind === 'source_call')).toHaveLength(1); expect(sent.some(m => m.kind === 'source_job_cancel')).toBe(false); expect(seen.map(j => j.state)).toEqual(['running', 'succeeded']); vi.useRealTimers(); });
    it('recognizes cancellation and unknown outcomes without inventing results', async () => { let sent!: WireSDKRequest; const c = new Client(m => sent = m, () => { }); const p = c.call('b', 'scan', { root: '/repo', verify: false }); c.receive({ kind: 'source_call_ok', id: sent.id, job: job({ state: 'failed', outcome_unknown: true }) }); await expect(p).rejects.toMatchObject({ message: 'Job outcome unknown; check status.' }); expect(terminal(job({ state: 'canceled' }))).toBe(true); c.dispose(); });
});

it('distinguishes mutation tracking from cached history reads',async()=>{
 const mutations:boolean[]=[];
 const c=new Client(m=>queueMicrotask(()=>c.receive({kind:'source_call_ok',id:m.id,job:job({operation:m.operation,result:{}})})),(_j,mutation)=>mutations.push(!!mutation));
 await c.call('b','scan',{root:'/repo',verify:false});
 await c.call('b','history',{root:'/repo',enrich:false});
 await c.call('b','history',{root:'/repo',enrich:true,max_commits:100});
 expect(mutations).toEqual([true,false,true]);c.dispose();
});

it('rejects unsafe request integers and non-finite values before serialization',async()=>{
 const sent:WireSDKRequest[]=[];const c=new Client(m=>sent.push(m),()=>{});
 for(const max_bytes of [Number.MAX_SAFE_INTEGER+1,NaN,Infinity,1.5]) {
  await expect(c.call('b','inspect',{root:'/repo',id:'file',max_bytes})).rejects.toMatchObject({code:'invalid_argument'});
 }
 expect(sent).toHaveLength(0);c.dispose();
});


it('shows a display window around returned source without changing tagged values', () => {
 expect(snippet('header\nsecond\nthird\nfunc run() {\n target()\n}\n', 'target')).toContain('target()');
 expect(snippet('header\nsecond\nthird\nfunc run() {\n target()\n}\n', 'target').startsWith('…\n')).toBe(true);
 expect(snippet('file header\nbody', 'path-only-match')).toBe('file header\nbody');
 expect(snippet({base64:'/w=='}, 'anything')).toBe('base64:/w==');
});
