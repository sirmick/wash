import { For, Show, createSignal, onCleanup, onMount } from 'solid-js';
import { Button, FilePicker, Markdown, MenuBar, Menu, MenuItem, MenuSeparator, Tab, Splitter, StatusBar, createAppBus, tokens } from '@wash/ui';
import { Hit, Project, SearchTools } from './Explore';
import { exploreStyles } from './exploreStyles';
import type { GraphScope } from './relationships';
import { FolderOpen } from 'lucide-solid';
import type * as S from './generated/source';
import { Log } from './Log';
import { Relationships } from './Relationships';
import { Breadcrumbs, SourcePreview } from './SourcePreview';
import { Client, Pages, initial, display, terminal, integerLabel, rangeLabel, type Saved, type View } from './controller';
export function App(props: {
    instance: string;
    host: HTMLElement;
}) {
    const [saved, setSaved] = createSignal<Saved>({ ...initial });
    const [folder, setFolder] = createSignal('');
    const [picking, setPicking] = createSignal(false);
    const [error, setError] = createSignal<string>();
    const [notice, setNotice] = createSignal('');
    const [status, setStatus] = createSignal<S.StatusResult>();
    const [result, setResult] = createSignal<S.OverviewResult | S.SearchResult | S.RelatedResult | S.HistoryResult>();
    const [inspect, setInspect] = createSignal<S.InspectResult>();
    const [project,setProject] = createSignal<S.ProjectSummary>();
    const [trail,setTrail] = createSignal<string[]>([]);
    const [ahead,setAhead] = createSignal<string[]>([]);
    const [entities, setEntities] = createSignal<Record<string, S.InspectResult>>({});
    const [job, setJob] = createSignal<S.WireJob>();
    const [activeTab, setActiveTab] = createSignal<View | 'log'>('overview');
    const [logs, setLogs] = createSignal<string[]>([]);
    const [split, setSplit] = createSignal(65);
    let body!: HTMLDivElement;
    let centerGraph: ((id:string,scope?:GraphScope)=>void) | undefined;
    const running = () => !!job() && !terminal(job()!);
    const hasQuery = () => !!saved().query.trim() || saved().mode==='files' || saved().mode==='symbols';
    const canLoad = (view: View) => !!status()?.indexed && (view !== 'related' || !!saved().center || !!relatedID());
    const viewNames = {overview:'Overview',search:'Search',related:'Relationships',history:'History',log:'Log'};
    let lastJobLog = '';
    const log = (message: string) => {
        const clean = message.replace(/[\x00-\x08\x0b-\x1f\x7f-\x9f]/g, '').slice(0, 6000);
        setLogs(lines => [...lines, `[${new Date().toLocaleTimeString()}] ${clean}`].slice(-1000));
        update({ log: logs().slice(-100) });
    };
    const showLog = () => { setActiveTab('log'); update({ tab: 'log' }); };
    const relatedID = () => inspect()?.historical || inspect()?.component ? '' :
        inspect()?.definition?.id ?? inspect()?.reference?.container ?? inspect()?.file?.id ?? '';
    const [graphStart,setGraphStart] = createSignal<{id:string;scope?:GraphScope}>();
    const [graphRevision,setGraphRevision] = createSignal<string | undefined>(undefined, {equals:false});
    const [busy, setBusy] = createSignal(false);
    const [ref, setRef] = createSignal<S.RefName>('HEAD');
    const [maxCommits, setMaxCommits] = createSignal('100');
    let page: Pages<any> | undefined;
    let selectionEpoch = 0;
    let bindingEpoch = 0;
    let labelEpoch = 0;
    let refreshEpoch = 0;
    let lastPublication = '';
    let staleAttempt: string | undefined;
    let joiningJob: { id: string; binding: string; epoch: number } | undefined;
    const entityKey = (id: string, revision = result()?.revision ?? '') => `${revision}:${id}`;
    const remember = (id: string, value: S.InspectResult) => setEntities(previous => ({ ...previous, [entityKey(id, value.revision)]: value }));
    const entity = (id: string) => entities()[entityKey(id)];
    const label = (id: string, fallback = 'View source') => {
        const value = entity(id);
        return value?.definition?.name ?? value?.reference?.written_target ?? value?.component?.name ?? (value?.file ? display(value.file.path) : fallback);
    };
    const hydrate = async (ids: string[], revision: string) => {
        const binding = saved().binding, root = saved().root, epoch = bindingEpoch;
        const labels = ++labelEpoch;
        const queue = [...new Set(ids)].filter(id => !entities()[entityKey(id, revision)]).slice(0, 40);
        // One background read leaves the other worker read slot for interaction.
        for (const id of queue) {
            if (epoch !== bindingEpoch || labels !== labelEpoch || result()?.revision !== revision) return;
            try {
                const value = await client.call(binding, 'inspect', { root, revision, id, max_bytes: 256 });
                if (epoch === bindingEpoch && result()?.revision === revision) remember(id, value);
            } catch { /* Explicit selection still reports any current error. */ }
        }
    };
    const update = (part: Partial<Saved>) => { setSaved({ ...saved(), ...part }); bus.saveState(saved()); };
    const client = new Client(m => bus.send(m), (j, mutation) => {
        if (j.binding_id !== saved().binding) return;
        // The service stamps job.revision only on publication. A cached history
        // read has a result.revision too, but must never trigger another read.
        if (j.state === 'succeeded' && (j.operation === 'scan' || j.operation === 'history') &&
            (j.revision || mutation || j.id === job()?.id) && j.id !== lastPublication) {
            lastPublication = j.id;
            // A saved terminal job is followed by the initial status read.
            // A live notification can also race that read.
            if (status() || !mutation) void refresh(true);
        }
        if (mutation || job()?.id === j.id || (joiningJob?.id === j.id && joiningJob.epoch === bindingEpoch && joiningJob.binding === j.binding_id)) {
        if (!Number.isSafeInteger(j.sequence)) {
            fail({code:'unsupported', message:'Job sequence exceeds exact browser integer range; check status explicitly.'}, 'Job update');
            return;
        }
        if (job()?.id === j.id && job()!.sequence > j.sequence)
            return;
        setJob(j);
        update({ jobID: j.id });
        const progress = terminal(j) ? '' : progressLabel(j.progress);
        const signature = `${j.id}:${j.state}:${progress}:${j.error?.message ?? ''}`;
        if (lastJobLog !== signature) {
            lastJobLog = signature;
            log(`${j.operation}: ${j.state}${progress ? ' — '+progress : ''}${j.error ? ' — '+j.error.code+': '+j.error.message : ''}`);
            if(j.state==='succeeded' && j.result && typeof j.result==='object') {
                const result=j.result as Partial<S.ScanResult>;
                if(j.operation==='scan') log(`Found ${integerLabel(result.discovered)} files · ${integerLabel(result.read)} read · ${integerLabel(result.reused)} reused · ${integerLabel(result.deleted)} removed`);
                if(j.operation==='scan' && result.health) log(coverageLabel(result.health));
                for(const d of (result.diagnostics ?? []).slice(0,100)) log(`${d.severity} ${d.code}: ${d.message}${d.path ? ' — '+display(d.path) : ''}`);
            }
        }
    } });
    const fail = (e: unknown, action = 'Operation') => {
        const a = e as S.APIError;
        setNotice('');
        if (a.code === 'stale_revision' && saved().binding) {
            // Only repeat reads. In particular, never replay Open or a write.
            const target = a.current_revision ?? status()?.revision ?? '';
            if (target !== staleAttempt) {
                staleAttempt = target;
                void refresh(true);
                if (action === 'Open') setNotice('The index changed. Choose the file again to open it.');
                return;
            }
        }
        if (a.code === 'canceled') {
            setNotice(`${action} canceled.`);
            return;
        }
        setError(a.code === 'busy' ? 'The indexer is busy.' :
            a.code === 'stale_revision' ? 'The index changed again before the view could update.' : `${action} failed.`);
        if (job()?.error !== e) log(`${action} — ${a.code ?? 'error'}: ${a.message ?? String(e)}`);
    };
    const currentBinding = (binding: string, epoch: number) => epoch === bindingEpoch && binding === saved().binding;
    const attachJob = async (binding: string, epoch: number, id: string) => {
        const joining = { id, binding, epoch };
        joiningJob = joining;
        try {
            const r = await client.request({ kind: 'source_job_get', job_id: id });
            if (!currentBinding(binding, epoch)) return;
            if (!r.job || r.job.binding_id !== binding || r.job.id !== id)
                throw { code: 'io_failure', message: 'Job does not belong to the selected folder.', retryable: false };
            client.job(r.job, true);
            if (!terminal(r.job)) void watchJob(binding, epoch, id);
        } finally { if (joiningJob === joining) joiningJob = undefined; }
    };
    const watchJob = async (binding: string, epoch: number, id: string) => {
        while(currentBinding(binding, epoch) && job()?.id===id && !terminal(job()!)) {
            await new Promise(resolve => setTimeout(resolve, 750));
            if(!currentBinding(binding, epoch) || job()?.id !== id) return;
            if(terminal(job()!)) break;
            try {
                const r=await client.request({kind:'source_job_get',job_id:id});
                if(!currentBinding(binding, epoch)) return;
                if(r.job) client.job(r.job);
            } catch(e) { if(currentBinding(binding, epoch)) fail(e); return; }
        }
    };
    const rejoin = async (binding: string, epoch: number, previousJob = '') => {
        // Subscribe before the snapshot/get so a completion cannot fall into
        // the gap between fetching a running job and starting its updates.
        await client.request({ kind: 'source_subscribe', binding_id: binding });
        if (!currentBinding(binding, epoch)) return;
        const r = await client.request({ kind: 'source_binding_get', binding_id: binding });
        if (!currentBinding(binding, epoch)) return;
        const id = r.active_job_id || previousJob;
        if (!id) return;
        try {
            await attachJob(binding, epoch, id);
        } catch (e) {
            // A saved job may expire while its published index is still usable.
            if (!currentBinding(binding, epoch)) return;
            if (r.active_job_id || (e as S.APIError).code !== 'invalid_argument') throw e;
            setJob(undefined);
            update({jobID:''});
            log('Previous job details unavailable. Checking the saved index.');
        }
    };
    const run = async (fn: () => Promise<unknown>, action = 'Operation') => { const epoch = bindingEpoch; setError(undefined); try {
        await fn();
    }
    catch (e) {
        if (epoch !== bindingEpoch) return;
        fail(e, action);
        const active = (e as S.APIError & { active_job_id?: string });
        if (active.code === 'busy' && active.active_job_id && saved().binding) {
            try { await attachJob(saved().binding, epoch, active.active_job_id); }
            catch (joinError) { if (epoch === bindingEpoch) fail(joinError); }
        }
    } };
    const recover = async () => {
        const previous = saved();
        if (!previous.root) return;
        const epoch = ++bindingEpoch;
        setStatus(undefined);
        staleAttempt = undefined;
        page?.invalidate();
        selectionEpoch++;
        await run(async () => {
            const r = await client.request({ kind: 'source_select_root', arguments: { root: previous.root } });
            if (epoch !== bindingEpoch) return;
            if (!r.binding) throw { code: 'io_failure', message: 'Binding unavailable' };
            const binding = r.binding.binding_id;
            update({ root: r.binding.root, binding });
            await rejoin(binding, epoch, binding === previous.binding ? previous.jobID : '');
            if (!currentBinding(binding, epoch)) return;
            await refresh(true);
        });
    };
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
            setLogs(Array.isArray(v.log) ? v.log.filter(x=>typeof x==='string').slice(-100) : []);
            setActiveTab(v.tab ?? v.view ?? 'overview');
            setFolder(v.root);
            void recover();
        }, onReconnect: () => { void recover(); } });
    onMount(() => {
        bus.send({ kind: 'source_window_ready' });
        const key=(e:KeyboardEvent)=>{
            if((e.ctrlKey||e.metaKey)&&e.key.toLowerCase()==='o'){e.preventDefault();setPicking(true);}
            if(e.key==='Escape' && !picking() && saved().view==='related') clearSelection();
        };
        props.host.addEventListener('keydown',key);
        onCleanup(()=>props.host.removeEventListener('keydown',key));
    });
    onCleanup(() => { bindingEpoch++; page?.invalidate(); client.dispose(); });
    const refresh = (force = false) => run(async () => {
        const {binding, root} = saved(), epoch = bindingEpoch, request = ++refreshEpoch;
        const r = await client.call(binding, 'status', {root});
        if (!currentBinding(binding, epoch) || request !== refreshEpoch) return;
        const previous = status();
        setStatus(r);
        if (!force && previous?.revision === r.revision && previous?.indexed === r.indexed) return;
        // Retire old cursors, labels and pending inspections together. Keep
        // the active tab (including Log) and the user's current query.
        labelEpoch++;
        selectionEpoch++;
        setEntities({});
        setInspect(undefined);
        setTrail([]);setAhead([]);
        resetPage();
        if (!r.indexed) {
            setGraphStart(undefined);
            clearSelection();
            return;
        }
        const {view, selection, center} = saved();
        if(view!=='overview'){
            const info=await client.call(binding,'overview',{root,limit:1,revision:r.revision});
            if(!currentBinding(binding,epoch)||request!==refreshEpoch)return;
            setProject(info.project);
            if(saved().view!==view)return;
        }
        if (view === 'related' && center && graphStart() && centerGraph) {
            setGraphRevision(r.revision);
        } else if (canLoad(view)) {
            void load(view, false, false);
        }
        if (selection && saved().selection===selection) {
            await select(selection, r.revision, true);
            if (currentBinding(binding, epoch) && request === refreshEpoch && saved().view === 'related' &&
                !saved().center && relatedID()) void load('related', false, false);
        }
    }, 'Status check');
    const resetPage = () => {
        page?.invalidate();
        page = undefined;
        setResult(undefined);
        setBusy(false);
    };
    const editQuery = (patch: Partial<Saved>, submit=false) => {
        update(patch);
        resetPage();
        setError(undefined);
        if(submit) void load('search');
    };
    const find = (query:string,mode:'files'|'text'|'symbols',language='') =>
        editQuery({query,mode,language,prefix:'',symbolKind:''},true);
    const load = async (view: View = saved().view, more = false, activate = true, focus?:string,scope?:GraphScope) => {
        if (!saved().binding || (!canLoad(view)&&!(focus&&status()?.indexed)))
            return;
        if (focus && centerGraph && saved().view==='related') {centerGraph(focus,scope);return;}
        if(activate) { setActiveTab(view); update({tab:view}); setNotice(''); }
        setError(undefined);
        if (!more) {
            const previousView=saved().view;
            resetPage();
            update({view});
            if (view === 'related') {
                const id = focus || (previousView==='related' ? saved().center : relatedID()) || saved().center;
                if (!id) return;
                const revision = status()?.revision;
                setGraphRevision(revision);
                update({center:id});
                setGraphStart({id,scope});
                return;
            }
            // Opening, restoring or reloading a blank Search is navigation only.
            if (view === 'search' && !hasQuery()) return;
            const common = { root: saved().root, limit: 40 };
            const {query,mode,language,prefix,symbolKind} = saved();
            const path = prefix?.trim().replace(/^\.\//,'').replace(/\/+$/,'');
            const args = view === 'search' ? { ...common, text: query,mode:mode??'all',
                ...(language&&{language}),...(path&&{path_prefix:path}),...(mode==='symbols'&&symbolKind&&{symbol_kind:symbolKind})
            } : view === 'history' ? { ...common, ref: ref(), enrich: false } : common;
            page = new Pages(view, saved().binding, args as any);
        }
        setBusy(true);
        const current = page;
        try {
            if (current && await current.load(client, more) && current === page) {
                setResult(current.result);
                const value = current.result;
                if(value && 'components' in value)setProject(value.project);
                if (value && 'entry_points' in value) void hydrate(value.entry_points?.map((e: S.EntryPoint) => e.definition) ?? [], value.revision);
            }
        }
        catch (e) {
            if (current === page)
                fail(e, viewNames[view]);
        }
        finally {
            if (current === page)
                setBusy(false);
        }
    };
    const bind = async () => {
        const epoch = ++bindingEpoch;
        lastPublication = '';
        staleAttempt = undefined;
        labelEpoch++;
        resetPage();
        selectionEpoch++;
        setNotice('');
        setInspect(undefined);
        setGraphStart(undefined);
        setGraphRevision(undefined);
        setProject(undefined);setTrail([]);setAhead([]);
        setEntities({});
        setStatus(undefined);
        setJob(undefined);
        setLogs([]); lastJobLog=''; setActiveTab('overview');
        update({ ...initial, tab:'overview', log:[], center:'' });
        await run(async () => {
        const r = await client.request({ kind: 'source_select_root', arguments: { root: folder() } });
        if (epoch !== bindingEpoch)
            return;
        if (!r.binding)
            throw { code: 'io_failure', message: 'Binding missing' };
        update({ root: r.binding.root, binding: r.binding.binding_id, selection: '', jobID: '' });
        log(`Folder: ${r.binding.root}`);
        await rejoin(r.binding.binding_id, epoch);
        if (!currentBinding(r.binding.binding_id, epoch)) return;
        await refresh(true);
        }, 'Opening folder');
    };
    const clearSelection = () => {
        selectionEpoch++;
        setTrail([]);setAhead([]);
        setInspect(undefined);
        update({selection:''});
    };
    const select = async (id: string, revision = result()?.revision, restoring = false, moving=false) => {
        if (saved().selection===id && inspect()?.revision===revision && inspect()) return;
        const previous=saved().selection;
        if(!restoring&&!moving&&previous&&previous!==id){
            setTrail(old=>[...old,previous].slice(-50));setAhead([]);
        }
        update({ selection: id });
        const epoch = ++selectionEpoch;
        setInspect(undefined);
        setError(undefined);
        try {
        const r = await client.call(saved().binding, 'inspect', { root: saved().root, revision, id,
            max_bytes: project()?.readme?.id===id ? 65536 : 8192, context_lines: 3, navigation:true });
        if (epoch === selectionEpoch) {
            setInspect(r);
            remember(id, r);
            if (r.component?.files) void hydrate(r.component.files.slice(0, 12), r.revision);
        }
    }
    catch (e) {
        if (epoch !== selectionEpoch) return;
        if (restoring && (e as S.APIError).code === 'not_found') clearSelection();
        else fail(e, 'Inspect');
    } };
    const signature = async (id:string) => {
        const r = await client.call(saved().binding,'inspect',{root:saved().root,id,revision:inspect()?.revision,max_bytes:512});
        return typeof r.excerpt==='string' ? r.excerpt.split('\n')[0].trim() : '';
    };
    const jump = (id:string,scope?:GraphScope) => {
        if(saved().view!=='related') void select(id,result()?.revision??inspect()?.revision);
        void load('related',false,true,id,scope);
    };
    const move = (forward:boolean) => {
        const id=(forward?ahead():trail()).at(-1);
        if(!id)return;
        const previous=saved().selection;
        (forward?setAhead:setTrail)(old=>old.slice(0,-1));
        (forward?setTrail:setAhead)(old=>[...old,previous]);
        void select(id,status()?.revision,false,true);
    };
    const open = (selector: {
        id: string;
    } | {
        directory: S.Path;
    }, revision = inspect()?.revision ?? result()?.revision) => run(async () => {
        const epoch = bindingEpoch;
        const r = await client.call(saved().binding, 'open', { root: saved().root, revision, ...selector });
        if (epoch !== bindingEpoch) return;
        setNotice(r.state === 'missing_target' ? 'This file or folder is no longer available.' :
            r.state === 'opened_stale' ? 'The file has changed since indexing. It opened without jumping to the old position.' : '');
    }, 'Open');
    const scan = (verify: boolean) => run(async () => {
        const {binding, root} = saved();
        setNotice('');
        log(`${verify ? 'Verify' : 'Index'} requested. Git ignore rules enabled.`);
        await client.call(binding, 'scan', { root, verify });
    }, 'Indexing');
    const historyLoad = () => run(async () => {
        const limit = Number(maxCommits());
        if (!/^\d+$/.test(maxCommits()) || !Number.isSafeInteger(limit) || limit < 1 || limit > 10000) throw {code: 'invalid_argument', message: 'History limit must be a whole number from 1 to 10,000.', retryable: false};
        setNotice('');
        await client.call(saved().binding, 'history', { root: saved().root, ref: ref(), enrich: true, max_commits: limit, mode: 'merge', limit: 40 });
    }, 'History update');
    const cancelJob = () => {
        const current = job(), binding = saved().binding, epoch = bindingEpoch;
        if (!current || terminal(current)) return;
        return run(async () => {
            const r = await client.request({ kind: 'source_job_cancel', job_id: current.id });
            if (currentBinding(binding, epoch) && job()?.id === current.id && r.job) client.job(r.job);
        });
    };
    const pick = (id: string, title: string) => <Button variant="ghost" title={id} onClick={() => select(id)}>{title}</Button>;
    return <div class="sg"><Show when={picking()}><FilePicker open={picking()} mode="directory" host={props.host} hostInstanceID={props.instance} start={folder() || saved().root} onConfirm={path => { setFolder(path); setPicking(false); void bind(); }} onCancel={() => setPicking(false)} data-testid="sourcegraph-folder-picker"/></Show><style>{`
 .sg{display:flex;flex:1;width:100%;flex-direction:column;height:100%;min-width:0;min-height:0;container-type:inline-size;container-name:sourcegraph;font:${tokens.type.textMd}}
 .sg .context{display:flex;align-items:center;gap:8px;padding:5px 10px;border-bottom:1px solid ${tokens.borderMenu};flex-shrink:0;background:${tokens.bgMenu}}
 .sg .folder{flex:1;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;text-align:left;background:none;border:0;color:${tokens.fg};font:${tokens.type.monoSm};cursor:pointer}
 .sg .tabs{display:flex;overflow-x:auto;flex-shrink:0;background:${tokens.bgMenu};border-bottom:1px solid ${tokens.borderMenu}}
 .sg .body{display:grid;flex:1;min-height:0;overflow:hidden}.sg main,.sg aside{min-width:0;min-height:0;overflow:auto;padding:12px}.sg aside{border-left:1px solid ${tokens.borderMenu}}
 .sg aside .inspector-title{display:flex;justify-content:space-between;align-items:center}
 .sg .entry-title{display:flex;align-items:center;gap:8px;flex-wrap:wrap}
 .sg aside .symbol{font:${tokens.type.monoMd};font-weight:bold;overflow-wrap:anywhere}
 .sg aside .inspector-actions{display:flex;flex-wrap:wrap;gap:6px;margin:10px 0}
 .sg .controls{display:flex;gap:8px;align-items:center;margin-bottom:10px;flex-wrap:wrap}.sg section{margin-bottom:16px}.sg article{padding:8px 0;border-bottom:1px solid ${tokens.borderMenu};overflow-wrap:anywhere}
 .sg pre{white-space:pre-wrap;overflow-wrap:anywhere}.sg small{color:${tokens.fgMuted};display:block}.sg .error{display:flex;gap:10px;align-items:center;color:${tokens.fgDanger};padding:6px 10px;font:${tokens.type.textSm};flex-shrink:0}
 .sg input{max-width:100%}.sg h2{font:${tokens.type.titleSm};margin:12px 0 8px}.sg details{margin:6px 0;color:${tokens.fgMuted}}.sg summary{cursor:pointer;font:${tokens.type.textSm}}
 .sg .coverage-summary{margin:12px 0;padding:12px;border:1px solid ${tokens.borderMenu};border-radius:6px;overflow-wrap:anywhere}
 .sg .coverage-summary summary{cursor:pointer;margin-top:8px}
 .sg .coverage-summary small{display:block;margin:4px 0}
 .sg .coverage-summary article{padding:6px 0}
 .sg .empty-state{padding:48px 20px;text-align:center;color:${tokens.fgMuted}}.sg .search-snippet{margin:6px 0;color:${tokens.fg};font:${tokens.type.monoSm};max-height:5em;overflow:hidden}.sg .source-path{margin:4px 0}.sg .digest{font:${tokens.type.monoSm};overflow-wrap:anywhere}.sg .coverage-summary{padding:8px 0;font:${tokens.type.textSm}}
 .sg .source-log{flex:1;min-height:0;position:relative;display:flex;flex-direction:column}.sg .source-log-accessible{position:absolute;width:1px;height:1px;overflow:hidden;clip-path:inset(50%)}
 @container sourcegraph (max-width:640px){.sg .body{grid-template-columns:minmax(0,1fr)!important}.sg .divider{display:none}.sg aside{border-left:0;border-top:1px solid ${tokens.borderMenu}}}
 ${exploreStyles}`}</style>
 <MenuBar testidPrefix="source-menu" menus={[
    {id:'file',label:'File',render:(at,close)=><Menu {...at} onDismiss={close}>
      <MenuItem label="Open folder…" trailing="Ctrl+O" onClick={()=>{close();setPicking(true);}}/>
      <MenuSeparator/>
      <MenuItem label="Refresh index" disabled={!status()?.indexed||running()} onClick={()=>{close();void scan(false);}}/>
      <MenuItem label="Verify content" disabled={!status()?.indexed||running()} onClick={()=>{close();void scan(true);}}/>
      <MenuSeparator/>
      <MenuItem label="Open folder in Files" disabled={!status()?.indexed} onClick={()=>{close();void open({directory:'.'});}}/>
    </Menu>},
    {id:'view',label:'View',render:(at,close)=><Menu {...at} onDismiss={close}>
      <MenuItem label="Check status" disabled={!saved().binding} onClick={()=>{close();void refresh();}}/>
      <MenuItem label="Indexer log" onClick={()=>{close();showLog();}}/>
    </Menu>}
 ]}/>
 <div class="context"><FolderOpen size={14}/><button data-wash-hit class="folder" title={saved().root||'Open folder'} onClick={()=>setPicking(true)}>{saved().root||'No folder open'}</button>
   <Show when={saved().binding}><Button disabled={!status()||running()} onClick={()=>scan(false)}>{status()?.indexed?'Refresh index':'Index folder'}</Button></Show>
   <Show when={running()}><Button onClick={cancelJob}>Cancel job</Button></Show>
 </div>
 <div class="tabs" role="tablist" aria-label="Source views"><For each={['overview','search','related','history','log'] as const}>{tab=><Tab role="tab" active={activeTab()===tab} aria-selected={activeTab()===tab} disabled={tab!=='log' && !canLoad(tab)} onClick={()=>tab==='log'?showLog():void load(tab)}>{viewNames[tab]}{tab==='log'&&error()?' ●':''}</Tab>}</For></div>
 <Show when={error()&&activeTab()!=='log'}><div role="alert" class="error"><span>{error()}</span><Button variant="ghost" onClick={showLog}>View log</Button></div></Show>
 <Show when={notice()&&activeTab()!=='log'}><div role="status" class="controls" style={{padding:'4px 10px'}}>{notice()}</div></Show>
 <Show when={activeTab()==='log'}><Log lines={logs().length ? logs() : ['No indexing activity yet. Open a folder, then choose Index folder.']}/></Show>
 <div ref={body} class="body" style={{display:activeTab()==='log'?'none':'grid','grid-template-columns':saved().selection||inspect()?`minmax(0, ${split()}fr) 5px minmax(240px, ${100-split()}fr)`:'minmax(0,1fr)'}}>
 <main classList={{'rel-main':saved().view==='related'}}>
 <Show when={saved().view==='related' && graphStart()} keyed>{start=>
    <Relationships initial={start.id} scope={start.scope} revision={graphRevision()} selected={saved().selection}
        fetch={args=>client.call(saved().binding,'related',{root:saved().root,...args})}
        focus={id=>update({center:id})} onReady={fn=>centerGraph=fn} select={select} open={open}
        fail={e=>fail(e,'Relationships')}/>
 }</Show>
 <Show when={saved().view === 'search' && status()?.indexed}>
    <SearchTools state={saved()} summary={project()} enabled={hasQuery()} busy={busy()} change={editQuery} submit={()=>void load('search')}/>
 </Show>
 <Show when={saved().view === 'history' && status()?.indexed}><div class="controls"><label>Ref <input aria-label="History ref" value={typeof ref() === 'string' ? ref() as string : display(ref())} onInput={e => setRef(e.currentTarget.value)}/></label><label>Max commits <input aria-label="Max commits" type="number" min="1" max="10000" value={maxCommits()} onInput={e => setMaxCommits(e.currentTarget.value)}/></label><Button disabled={running()} onClick={historyLoad}>Load history</Button><small>Cached reads only until Load history. Merge, bounded to {maxCommits()} commits.</small></div></Show>
 <Show when={!saved().binding}><section class="empty-state"><FolderOpen size={32}/><h2>Explore a source folder</h2><p>Choose a folder to find its files, symbols and starting points.</p><Button onClick={()=>setPicking(true)}>Open folder…</Button></section></Show><Show when={saved().binding && status() && !status()!.indexed}><section class="empty-state"><h2>This folder has no index yet</h2><p>Use Index folder to search source and explore its structure.</p></section></Show><Show when={busy()}>Loading…</Show><Show when={result()}>{r => <><Show when={saved().view==='overview'}><Show when={project()}>{summary=><Project summary={summary()} root={saved().root} choose={lang=>find("", "files",lang)} read={select}/>}</Show><Meta result={r()} inspect={select}/></Show>
 <Show when={'components' in r()}>
    <h2>Entry points</h2>
    <Show when={(r() as S.OverviewResult).entry_points?.length}>
        <small>These functions can start a program. Source graph hasn’t checked which ones your build includes.</small>
    </Show>
    <For each={(r() as S.OverviewResult).entry_points}>{e => {
        const entry = describeEntry(e);
        return <article>
            <div class="entry-title">{pick(e.definition, label(e.definition, entry.symbol))}<small>{entry.description}</small></div>
            <Show when={entity(e.definition)?.file}><small class="source-path">{display(entity(e.definition)!.file!.path)}</small></Show>
            <For each={entry.constraints}>{tag => <small>Build constraint <code>{tag}</code></small>}</For>
        </article>;
    }}</For>
    <h2>Components</h2>
    <For each={(r() as S.OverviewResult).components}>{c => <article>
        {pick(c.id, c.name)}
        <Show when={c.kind}><small>{componentNames[c.kind] ?? c.kind.replaceAll(/[-_]/g, ' ')}</small></Show>
    </article>}</For>
 </Show>
 <Show when={'hits' in r()}><h2>Search results</h2>
    <Show when={(r() as S.SearchResult).hits?.length} fallback={<p>No results.</p>}>
        <For each={(r() as S.SearchResult).hits}>{h=>
            <Hit hit={h} query={saved().query} select={select} related={jump} open={id=>open({id},r().revision)}/>
        }</For>
    </Show>
 </Show>
 <Show when={'commits' in r()}><h2>Cached history</h2><small>Complete: {String((r() as S.HistoryResult).history_coverage.complete)} · Shallow: {String((r() as S.HistoryResult).history_coverage.shallow)} · Bounded: {String((r() as S.HistoryResult).history_coverage.bounded)}</small><For each={(r() as S.HistoryResult).history_coverage.missing_objects ?? []}>{id => <small>Missing history object: {id}</small>}</For><For each={(r() as S.HistoryResult).history_coverage.refs ?? []}>{v => <Button variant="ghost" onClick={() => setRef(v.name)}>{display(v.name)} · {v.object_id}</Button>}</For><Show when={(r() as S.HistoryResult).commits?.length} fallback={<p>No cached commits.</p>}><For each={(r() as S.HistoryResult).commits}>{c => <article><strong>{c.object_id}</strong><p>{display(c.message)}</p><small>{display(c.author.name)}</small></article>}</For></Show><For each={(r() as S.HistoryResult).changes}>{c => <article>{display(c.path)} · {c.kind} · parent {integerLabel(c.parent_ordinal)}<For each={(['before', 'after'] as const).filter(side => side === 'before' ? c.before_blob : c.after_blob)}>{side => <Button onClick={() => run(async () => { const epoch = ++selectionEpoch; const x = await client.call(saved().binding, 'inspect', { root: saved().root, revision: r().revision, historical: { commit: c.commit, parent_ordinal: c.parent_ordinal, side, blob: (side === 'before' ? c.before_blob : c.after_blob)!, path: c.path }, max_bytes: 8192 }); if (epoch === selectionEpoch)
            setInspect(x); })}>Inspect {side}</Button>}</For></article>}</For></Show>
 <Show when={r().next_cursor}><Button disabled={busy() || page?.stale} onClick={() => load(saved().view, true)}>More results</Button></Show></>}</Show></main>
 <Show when={saved().selection||inspect()}>
    <div class="divider"><Splitter container={body} thickness={5} min={40} max={80} onChange={setSplit}/></div>
    <aside>
        <div class="inspector-title"><h2 style={{flex:1}}>Inspect</h2>
            <Show when={trail().length||ahead().length}>
                <Button variant="icon" aria-label="Previous source" title="Previous source" disabled={!trail().length} onClick={()=>move(false)}>←</Button>
                <Button variant="icon" aria-label="Next source" title="Next source" disabled={!ahead().length} onClick={()=>move(true)}>→</Button>
            </Show>
            <Button variant="icon" aria-label="Close inspector" title="Close inspector" onClick={clearSelection}>×</Button>
        </div>
        <Show when={inspect()} fallback={<small>{error()?'Source unavailable':'Loading source…'}</small>}>{i => <>
            <strong class="symbol">{i().definition?.name ?? i().reference?.written_target ?? i().component?.name ?? (i().file ? display(i().file!.path).split('/').pop() : 'Historical source')}</strong>
            <Show when={i().definition?.extractor==='ctags'}><small>Definition from Universal Ctags</small></Show>
            <Show when={i().component?.files?.length}>
                <h2>Files</h2>
                <For each={i().component?.files?.slice(0, 12)}>{id => <div>{pick(id, label(id, 'Inspect file'))}</div>}</For>
                <Show when={(i().component?.files?.length ?? 0) > 12}><small>First 12 files shown.</small></Show>
            </Show>
            <Show when={i().location}>{l => <>
                <Breadcrumbs path={l().path} open={i().historical ? undefined : directory=>open({directory})}/>
                <Show when={i().historical}><small>Historical bytes · {i().historical!.commit}</small></Show>
                <Show when={!i().historical}>
                    <div class="inspector-actions">
                        <Button size="sm" onClick={() => open({ id: saved().selection })}>Open in Wash</Button>
                        <Show when={relatedID() && (saved().view!=='related'||saved().center!==relatedID())}>
                            <Button size="sm" onClick={()=>load('related',false,true,relatedID())}>{saved().view==='related'?'Center here':'Related'}</Button>
                        </Show>
                    </div>
                </Show>
                <Show when={i().file?.id && i().file?.id===project()?.readme?.id && !i().historical && !i().definition && !i().reference && typeof i().excerpt==='string' && /\.m(d|arkdown)$/i.test(display(l().path))}
                    fallback={<SourcePreview value={i()} graph={jump} signature={signature} definition={id=>void select(id,i().revision)} search={find} open={id=>open({id},i().revision)}/>}>
                    <div class="readme"><Markdown text={i().excerpt as string}/></div>
                    <Show when={i().truncated}><small>Preview truncated. Open in Wash to read the full file.</small></Show>
                </Show>
                <details><summary>Source location</summary>
                    <small>Bytes {rangeLabel(l().range)} · Excerpt {rangeLabel(i().excerpt_range)}</small>
                    <code class="digest">{l().content}</code>
                </details>
            </>}</Show>
        </>}</Show>
    </aside>
 </Show></div>
 <StatusBar data-testid="source-status"><span style={{flex:1,overflow:'hidden','text-overflow':'ellipsis'}}>{saved().root||'Open a folder to begin'}{status()?.indexed?' · Index ready':''}</span><Show when={job()}><button data-wash-hit class="folder" style={{flex:'initial'}} onClick={showLog}>{running()?progressLabel(job()?.progress)||(job()?.operation==='history'?'Loading history…':'Indexing…'):job()?.state==='failed'?'Failed — view log':job()?.state==='canceled'?'Canceled':'Complete'}</button></Show></StatusBar></div>;
}
const componentNames: Record<string,string> = {
    'go-module': 'Go module', 'rust-workspace': 'Rust workspace', 'rust-package': 'Rust package',
    'rust-library': 'Rust library', 'rust-bin': 'Rust executable', 'rust-no-main': 'Rust program without main',
    'python-project': 'Python project', 'python-console-script': 'Python command',
    'npm-package': 'npm package', 'npm-bin': 'npm command', 'npm-library': 'npm library',
    'argv0-dispatch': 'Chooses a command by executable name',
};
function describeEntry(entry: S.EntryPoint) {
    const condition = entry.condition ?? '';
    const kind = entry.kind.replace(/-test-example-candidate$/, '');
    const names: Record<string,string> = {
        'go-main': 'Go entry point', 'rust-main': 'Rust binary entry point',
        'native-main-candidate': 'Possible C or C++ entry point', 'rust-start-candidate': 'Possible Rust entry point',
    };
    const role = condition.includes('role=example') ? ' · Likely an example' :
        condition.includes('role=test-helper') ? ' · Likely a test helper' : '';
    const constraints = condition.split('; ').filter(s => /^\/\/\s*(go:build|\+build)\s/.test(s))
        .map(s => s.replace(/^\/\/\s*(go:build|\+build)\s+/, ''));
    const platform = condition.match(/filename build tags=([^()]+) \(/)?.[1];
    if (platform) constraints.push(platform);
    return {symbol: kind === 'rust-start-candidate' ? '_start' : 'main',
        description: (names[kind] ?? 'Possible entry point') + role, constraints};
}
function coverageLabel(h: S.IndexHealth) {
    const symbols = h.symbols === undefined ? 'Refresh for symbol counts' : integerLabel(h.symbols)+' symbols'+(h.ctags_symbols ? ' ('+integerLabel(h.ctags_symbols)+' from Universal Ctags)' : '');
    return [h.coverage === 'complete' ? 'Complete parse coverage' : 'Partial parse coverage',
        integerLabel(h.parsed)+' of '+integerLabel(h.files)+' files parsed',
        integerLabel(h.parse_errors)+' with parser warnings', symbols,
        integerLabel(h.unsupported)+' unsupported', integerLabel(h.text_only)+' text only',
        integerLabel(h.skipped)+' skipped', integerLabel(h.binary)+' binary', integerLabel(h.errors)+' errors'].join(' · ');
}
function Meta(p: {
    result: Pick<S.OverviewResult, 'revision' | 'coverage' | 'diagnostics' | 'health'> & { truncated?: boolean };
    inspect: (id: string) => void;
}) {
    const rows = () => [...(p.result.coverage ?? [])].sort((a,b) => b.parse_errors - a.parse_errors || b.unsupported - a.unsupported);
    return <section class="coverage-summary" aria-label="Index coverage">
        <Show when={p.result.health} fallback={<small>Refresh the index for a coverage summary.</small>}>{h => <>
            <strong>{coverageLabel(h())}</strong>
            <Show when={h().zero_symbols?.length}><small>No symbols found in {h().zero_symbols?.join(', ')}</small></Show>
            <Show when={!h().zero_symbols?.length && h().no_definitions?.length}><small>No definition extraction for {h().no_definitions?.join(', ')}</small></Show>
            <Show when={h().no_calls?.length}><small>No call extraction for {h().no_calls?.join(', ')}</small></Show>
            <Show when={h().last_scan}><small>Last scan {h().last_scan} · Changes since this scan are unverified</small></Show>
        </>}</Show>
        <Show when={p.result.truncated}><small>More components available</small></Show>
        <details><summary>Coverage &amp; diagnostics</summary>
            <small>Index version {p.result.revision}</small>
            <For each={rows()}>{c => <article>
                <b>{c.language || 'Other files'}</b> · {integerLabel(c.parsed)} of {integerLabel(c.files)} parsed · {integerLabel(c.parse_errors)} with parser warnings
                <Show when={c.symbols !== undefined}> · {integerLabel(c.symbols)} symbols</Show>
                <Show when={c.ctags_symbols}> ({integerLabel(c.ctags_symbols)} from Ctags)</Show>
                <small>{integerLabel(c.text_only)} text only · {integerLabel(c.unsupported)} unsupported · {integerLabel(c.skipped)} skipped · {integerLabel(c.binary)} binary · {integerLabel(c.errors)} errors</small>
                <small>Definitions {c.capabilities?.definitions?.support ?? 'unknown'} · Calls {c.capabilities?.calls?.support ?? 'unknown'} · Imports {c.capabilities?.imports?.support ?? 'unknown'} · Resolution {c.capabilities?.resolution?.support ?? 'unknown'}</small>
                <Show when={c.example}>{issue => <small>Example <Button onClick={()=>p.inspect(issue().id)}>{display(issue().path)}</Button> {issue().message}</small>}</Show>
            </article>}</For>
            <For each={p.result.diagnostics}>{d => <small>{d.severity} {d.code} {d.message} {display(d.path)}</small>}</For>
        </details>
    </section>;
}
function progressLabel(value: unknown): string {
    if (!value || typeof value !== 'object') return '';
    const p = value as Partial<S.Progress>;
    const phase = typeof p.phase === 'string' ? p.phase : '';
    if (!p.files_done) return phase;
    const total = p.files_total ? ` / ${integerLabel(p.files_total)}` : '';
    return `${phase} · ${integerLabel(p.files_done)}${total} files`;
}
