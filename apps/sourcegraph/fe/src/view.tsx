import { For, Show, createSignal, onCleanup, onMount } from 'solid-js';
import { Button, SearchField, createAppBus, tokens } from '@wash/ui';
import { FolderOpen, RefreshCcw } from 'lucide-solid';
import type * as S from './generated/source';
import { Client, Pages, initial, display, ancestors, terminal, integerLabel, rangeLabel, type Saved, type View } from './controller';
export function App(props: {
    instance: string;
    host: HTMLElement;
}) {
    const [saved, setSaved] = createSignal<Saved>({ ...initial });
    const [folder, setFolder] = createSignal('');
    const [error, setError] = createSignal<S.APIError>();
    const [notice, setNotice] = createSignal('');
    const [status, setStatus] = createSignal<S.StatusResult>();
    const [result, setResult] = createSignal<S.OverviewResult | S.SearchResult | S.RelatedResult | S.HistoryResult>();
    const [inspect, setInspect] = createSignal<S.InspectResult>();
    const [job, setJob] = createSignal<S.WireJob>();
    const [busy, setBusy] = createSignal(false);
    const [candidates, setCandidates] = createSignal(false);
    const [ref, setRef] = createSignal<S.RefName>('HEAD');
    const [maxCommits, setMaxCommits] = createSignal(100);
    let page: Pages<any> | undefined;
    let selectionEpoch = 0;
    let bindingEpoch = 0;
    const update = (part: Partial<Saved>) => { setSaved({ ...saved(), ...part }); bus.saveState(saved()); };
    const client = new Client(m => bus.send(m), (j, mutation) => { if (j.binding_id !== saved().binding)
        return; if (mutation || job()?.id === j.id) {
        if (!Number.isSafeInteger(j.sequence)) {
            setError({code:'unsupported', message:'Job sequence exceeds exact browser integer range; check status explicitly.', retryable:false});
            return;
        }
        if (job()?.id === j.id && job()!.sequence > j.sequence)
            return;
        setJob(j);
        update({ jobID: j.id });
    } });
    const fail = (e: unknown) => setError(e as S.APIError);
    const run = async (fn: () => Promise<unknown>) => { setError(undefined); try {
        await fn();
    }
    catch (e) {
        fail(e);
    } };
    const resume = () => run(async () => { if (saved().jobID) {
        const r = await client.request({ kind: 'source_job_get', job_id: saved().jobID });
        if (r.job) {
            setJob(r.job);
            await client.request({ kind: 'source_subscribe', binding_id: saved().binding });
        }
    } });
    const recover = () => run(async () => { if (!saved().root)
        return; const r = await client.request({ kind: 'source_select_root', arguments: { root: saved().root } }); if (!r.binding)
        throw { code: 'io_failure', message: 'Binding unavailable' }; update({ binding: r.binding.binding_id }); await client.request({ kind: 'source_binding_get', binding_id: r.binding.binding_id }); await resume(); await check(); await load(saved().view); if (saved().selection)
        select(saved().selection); });
    const bus = createAppBus<S.WireSDKResponse>(props, { onMsg: m => { if (m.kind === 'source_launch') {
            const root = (m as unknown as {
                root: string;
            }).root;
            if (root && !saved().root) {
                setFolder(root);
                void bind();
            }
            return;
        } client.receive(m); }, onState: s => {
            if (!s || typeof s !== 'object')
                return;
            const v = s as Saved;
            setSaved({ ...initial, ...v });
            setFolder(v.root);
            void recover();
        }, onReconnect: () => { void recover(); } });
    onMount(() => bus.send({ kind: 'source_window_ready' }));
    onCleanup(() => { page?.invalidate(); client.dispose(); });
    const check = () => run(async () => { const b = saved().binding; const r = await client.call(b, 'status', { root: saved().root }); if (b === saved().binding)
        setStatus(r); });
    const load = async (view: View = saved().view, more = false) => {
        if (!saved().binding)
            return;
        setBusy(true);
        setError(undefined);
        if (!more) {
            page?.invalidate();
            const common = { root: saved().root, limit: 40 };
            const args = view === 'search' ? { ...common, text: saved().query } : view === 'history' ? { ...common, ref: ref(), enrich: false } : view === 'related' ? { ...common, id: saved().selection, direction: 'both', depth: 1, include_candidates: candidates() } : common;
            page = new Pages(view, saved().binding, args as any);
            setResult(undefined);
            update({ view });
        }
        const current = page;
        try {
            if (current && await current.load(client, more) && current === page)
                setResult(current.result);
        }
        catch (e) {
            if (current === page)
                fail(e);
        }
        finally {
            if (current === page)
                setBusy(false);
        }
    };
    const bind = () => run(async () => {
        const epoch = ++bindingEpoch;
        page?.invalidate();
        selectionEpoch++;
        setResult(undefined);
        setInspect(undefined);
        setStatus(undefined);
        setJob(undefined);
        const r = await client.request({ kind: 'source_select_root', arguments: { root: folder() } });
        if (epoch !== bindingEpoch)
            return;
        if (!r.binding)
            throw { code: 'io_failure', message: 'Binding missing' };
        update({ root: r.binding.root, binding: r.binding.binding_id, selection: '', jobID: '' });
        await client.request({ kind: 'source_binding_get', binding_id: r.binding.binding_id });
        await client.request({ kind: 'source_subscribe', binding_id: r.binding.binding_id });
        await check();
        await load('overview');
    });
    const select = (id: string) => { update({ selection: id }); const epoch = ++selectionEpoch; setInspect(undefined); void (async () => { try {
        const r = await client.call(saved().binding, 'inspect', { root: saved().root, revision: result()?.revision, id, max_bytes: 8192, context_lines: 3 });
        if (epoch === selectionEpoch)
            setInspect(r);
    }
    catch (e) {
        if (epoch === selectionEpoch)
            fail(e);
    } })(); };
    const open = (selector: {
        id: string;
    } | {
        directory: S.Path;
    }) => run(async () => { const r = await client.call(saved().binding, 'open', { root: saved().root, revision: inspect()?.revision ?? result()?.revision, ...selector }); setNotice(`${r.state}: ${display(r.location.path)}`); });
    const scan = (verify: boolean) => run(async () => { const r = await client.call(saved().binding, 'scan', { root: saved().root, verify }); setNotice(`Published ${r.revision}: ${integerLabel(r.read)} read, ${integerLabel(r.reused)} reused, ${integerLabel(r.deleted)} deleted. Reload views explicitly.`); await check(); });
    const historyLoad = () => run(async () => { const r = await client.call(saved().binding, 'history', { root: saved().root, ref: ref(), enrich: true, max_commits: maxCommits(), mode: 'merge', limit: 40 }); setNotice(`History published ${r.revision}. Reload cached history explicitly.`); });
    const pick = (id: string, label: string) => <Button variant="ghost" onClick={() => select(id)}>{label}</Button>;
    return <div class="sg"><style>{`
 .sg{display:flex;flex-direction:column;width:100%;min-width:0}.sg header,.sg nav,.sg .controls{display:flex;gap:6px;padding:8px;align-items:center;flex-wrap:wrap;border-bottom:1px solid ${tokens.borderMenu}}.sg .body{display:grid;grid-template-columns:150px minmax(230px,1fr) minmax(260px,32%);flex:1;min-height:0}.sg aside,.sg main{overflow:auto;padding:12px;border-right:1px solid ${tokens.borderMenu}}.sg nav{flex-direction:column;align-items:stretch}.sg section{margin-bottom:18px}.sg article{padding:8px 0;border-bottom:1px solid ${tokens.borderMenu}}.sg pre{white-space:pre-wrap;overflow-wrap:anywhere}.sg small{color:${tokens.fgMuted};display:block}.sg .error{color:${tokens.fgDanger};padding:10px}.sg input{max-width:100%}.sg h2{font-size:14px}.sg footer{padding:6px;overflow-wrap:anywhere}.sg svg text{fill:${tokens.fg};font-size:11px}.sg svg line{stroke:${tokens.fgMuted}}@media(max-width:720px){.sg .body{grid-template-columns:1fr 1fr}.sg nav{grid-column:1/-1;flex-direction:row}}
 `}</style><header><FolderOpen size={16}/><strong>Source graph</strong><SearchField aria-label="Absolute source folder" placeholder="/absolute/source/folder" value={folder()} onInput={e => setFolder(e.currentTarget.value)}/><Button onClick={bind}>Select folder</Button><Button disabled={!saved().binding} onClick={() => scan(false)}>{status()?.indexed ? 'Refresh' : 'Build index'}</Button><Button disabled={!saved().binding} onClick={() => scan(true)}>Verify content</Button><Button disabled={!job() || terminal(job()!)} onClick={() => run(async () => { const r = await client.request({ kind: 'source_job_cancel', job_id: job()!.id }); if (r.job)
        setJob(r.job); })}>Cancel job</Button></header>
 <Show when={error()}>{e => <div role="alert" class="error">{e().code}: {e().message}<Show when={e().current_revision}> Current revision: {e().current_revision}. Reload this view explicitly.</Show></div>}</Show><Show when={notice()}><div role="status">{notice()}</div></Show>
 <div class="body"><nav><For each={['overview', 'search', 'related', 'history'] as View[]}>{v => <Button disabled={!saved().binding || (v === 'related' && !saved().selection)} onClick={() => load(v)}>{v}</Button>}</For><Button disabled={!saved().binding} onClick={() => open({ directory: '.' })}>Open root in Files</Button><Button disabled={!saved().binding} onClick={check}>Check status</Button><small>{status() ? status()!.indexed ? `Indexed · ${status()!.freshness}` : 'Not indexed. Build explicitly.' : 'Select a source folder.'}</small></nav>
 <main><div class="controls"><Button disabled={!saved().binding || busy()} onClick={() => load()}><RefreshCcw size={13}/> Reload view</Button></div>
 <Show when={saved().view === 'search'}><form onSubmit={e => { e.preventDefault(); void load('search'); }}><SearchField aria-label="Search source" value={saved().query} onInput={e => update({ query: e.currentTarget.value })}/><Button type="submit">Search</Button></form></Show>
 <Show when={saved().view === 'related'}><label><input type="checkbox" checked={candidates()} onChange={e => { setCandidates(e.currentTarget.checked); void load('related'); }}/> Include candidates</label></Show>
 <Show when={saved().view === 'history'}><div class="controls"><label>Ref <input aria-label="History ref" value={typeof ref() === 'string' ? ref() as string : display(ref())} onInput={e => setRef(e.currentTarget.value)}/></label><label>Max commits <input aria-label="Max commits" type="number" min="1" max="10000" value={maxCommits()} onInput={e => setMaxCommits(Math.max(1, Math.min(10000, Number(e.currentTarget.value) || 100)))}/></label><Button onClick={historyLoad}>Load history</Button><small>Cached reads only until Load history. Merge, bounded to {maxCommits()} commits.</small></div></Show>
 <Show when={busy()}>Loading…</Show><Show when={result()}>{r => <><Meta result={r()}/>
 <Show when={'components' in r()}><h2>Components</h2><For each={(r() as S.OverviewResult).components}>{c => <article>{pick(c.id, c.name)}<small>{c.kind} · {c.files?.length ?? 0} files{(c.files?.length ?? 0) > 12 ? ' · first 12 shown' : ''}</small><For each={c.files?.slice(0, 12)}>{id => pick(id, id)}</For></article>}</For><h2>Entry points</h2><For each={(r() as S.OverviewResult).entry_points}>{e => <article>{pick(e.definition, e.definition)}<small>{e.kind} {e.condition} · {e.provenance.method} {e.provenance.version}</small></article>}</For></Show>
 <Show when={'hits' in r()}><h2>Search results</h2><Show when={(r() as S.SearchResult).hits?.length} fallback={<p>No results.</p>}><For each={(r() as S.SearchResult).hits}>{h => <article>{pick(h.id, h.location ? display(h.location.path) : h.id)}<Show when={h.location}><Button variant="ghost" onClick={() => open({ id: h.id })}>Open file</Button></Show><small>Score {h.score} {h.commit}</small></article>}</For></Show></Show>
 <Show when={'edges' in r()}><h2>Related neighborhood</h2><Graph edges={(r() as S.RelatedResult).edges ?? []} select={select}/><Show when={(r() as S.RelatedResult).edges?.length} fallback={<p>No relationships returned.</p>}><For each={(r() as S.RelatedResult).edges}>{e => <article>{pick(e.from, e.from)} → {e.to ? pick(e.to, e.to) : e.external_target}<small>{e.kind} · {e.state} · {e.provenance.method} {e.provenance.version}</small><For each={e.provenance.evidence ?? []}>{id => pick(id, `Evidence ${id}`)}</For></article>}</For></Show></Show>
 <Show when={'commits' in r()}><h2>Cached history</h2><small>Complete: {String((r() as S.HistoryResult).history_coverage.complete)} · Shallow: {String((r() as S.HistoryResult).history_coverage.shallow)} · Bounded: {String((r() as S.HistoryResult).history_coverage.bounded)}</small><For each={(r() as S.HistoryResult).history_coverage.missing_objects ?? []}>{id => <small>Missing history object: {id}</small>}</For><For each={(r() as S.HistoryResult).history_coverage.refs ?? []}>{v => <Button variant="ghost" onClick={() => setRef(v.name)}>{display(v.name)} · {v.object_id}</Button>}</For><Show when={(r() as S.HistoryResult).commits?.length} fallback={<p>No cached commits.</p>}><For each={(r() as S.HistoryResult).commits}>{c => <article><strong>{c.object_id}</strong><p>{display(c.message)}</p><small>{display(c.author.name)}</small></article>}</For></Show><For each={(r() as S.HistoryResult).changes}>{c => <article>{display(c.path)} · {c.kind} · parent {integerLabel(c.parent_ordinal)}<For each={(['before', 'after'] as const).filter(side => side === 'before' ? c.before_blob : c.after_blob)}>{side => <Button onClick={() => run(async () => { const epoch = ++selectionEpoch; const x = await client.call(saved().binding, 'inspect', { root: saved().root, revision: r().revision, historical: { commit: c.commit, parent_ordinal: c.parent_ordinal, side, blob: (side === 'before' ? c.before_blob : c.after_blob)!, path: c.path }, max_bytes: 8192 }); if (epoch === selectionEpoch)
            setInspect(x); })}>Inspect {side}</Button>}</For></article>}</For></Show>
 <Show when={r().next_cursor}><Button disabled={busy() || page?.stale} onClick={() => load(saved().view, true)}>More results</Button></Show></>}</Show></main>
 <aside><h2>Inspect</h2><Show when={inspect()} fallback={<p>Select a component, file, symbol or graph node to inspect indexed evidence.</p>}>{i => <><strong>{i().definition?.name ?? i().component?.name ?? (i().file ? display(i().file!.path) : saved().selection)}</strong><Meta result={i()}/><Show when={i().location}>{l => <><p>{display(l().path)}</p><small>Content: {l().content} · byte range {rangeLabel(l().range)}</small><Show when={!i().historical}><Button onClick={() => open({ id: saved().selection })}>Open in Wash</Button><For each={ancestors(l().path)}>{dir => <Button variant="ghost" onClick={() => open({ directory: dir })}>{display(dir)}</Button>}</For></Show></>}</Show><Show when={i().historical}><small>Historical bytes · {i().historical!.commit} · {display(i().historical!.path)}</small></Show><small>Excerpt bytes {rangeLabel(i().excerpt_range)}</small><pre>{typeof i().excerpt === 'string' ? i().excerpt as string : display(i().excerpt)}</pre><Show when={!i().historical && saved().selection}><Button onClick={() => load('related')}>Related</Button></Show></>}</Show></aside></div>
 <footer>{saved().root} <Show when={job()}> · Job {job()?.id}: {job()?.state} · {progressLabel(job()?.progress)}<Show when={job()?.result_unavailable}> · Result unavailable; reload reads explicitly</Show><Show when={job()?.outcome_unknown}> · Outcome unknown; check status</Show><Show when={job()?.error}> · {job()?.error?.code}: {job()?.error?.message}</Show></Show></footer></div>;
}
function Meta(p: {
    result: Pick<S.OverviewResult, 'revision' | 'coverage' | 'diagnostics'> & {
        truncated?: boolean;
    };
}) { return <section><small>Revision {p.result.revision} {p.result.truncated ? '· Truncated' : ''}</small><For each={p.result.coverage}>{c => <small>{c.language}: {integerLabel(c.indexed)} indexed / {integerLabel(c.files)} files · {integerLabel(c.text_only)} text only · {integerLabel(c.parse_errors)} parse errors · {integerLabel(c.unsupported)} unsupported · {integerLabel(c.skipped)} skipped · {integerLabel(c.binary)} binary · {integerLabel(c.errors)} errors · calls {c.capabilities.calls.support}, resolution {c.capabilities.resolution.support}</small>}</For><For each={p.result.diagnostics}>{d => <small>{d.severity} {d.code}: {d.message} {display(d.path)}</small>}</For></section>; }
export function Graph(p: {
    edges: S.Edge[];
    select: (id: string) => void;
}) { return <><svg role="img" aria-label="Returned relationship edges" viewBox={`0 0 560 ${Math.max(40, Math.min(12, p.edges.length) * 48)}`}><For each={p.edges.slice(0, 12)}>{(e, i) => <g><line x1="130" y1={i() * 48 + 20} x2="420" y2={i() * 48 + 20}/><text role="button" tabindex="0" onClick={() => p.select(e.from)} onKeyDown={k => { if (k.key === 'Enter')
    p.select(e.from); }} x="5" y={i() * 48 + 20}>{e.from.slice(0, 16)}</text><text role={e.to ? 'button' : undefined} tabindex={e.to ? '0' : undefined} onClick={() => { if (e.to)
    p.select(e.to); }} onKeyDown={k => { if (k.key === 'Enter' && e.to)
    p.select(e.to); }} x="430" y={i() * 48 + 20}>{(e.to ?? e.external_target ?? '').slice(0, 16)}</text><text x="180" y={i() * 48 + 14}>{e.kind} · {e.state}</text></g>}</For></svg><Show when={p.edges.length > 12}><small>Diagram shows first 12 returned edges; full page listed below.</small></Show></>; }

function progressLabel(value: unknown): string {
 if (!value || typeof value !== "object") return "";
 const p = value as Partial<S.Progress>;
 return `${typeof p.phase === "string" ? p.phase : ""} ${typeof p.files_done === "number" ? integerLabel(p.files_done) + " files" : ""}${typeof p.files_total === "number" && p.files_total > 0 ? " / " + integerLabel(p.files_total) : ""}`;
}
