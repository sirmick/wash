import { For, Show, createEffect, createMemo, createSignal, createUniqueId, on, onCleanup, onMount } from 'solid-js';
import { Button, Menu, MenuItem, MenuSeparator, Checkbox, tokens } from '@wash/ui';
import { ArrowLeft, ArrowRight, ChevronDown, FileCode, Folder, Globe, Box, Braces, List, Maximize, Minus, Network, Plus, SlidersHorizontal, CircleHelp } from 'lucide-solid';
import { ancestors, display } from './controller';
import type { RelatedRequest, RelatedResult, Path } from './generated/source';
import { addPage, categories, defaults, empty, evidenceIDs, height, inferredReason, layout, linkLabel as label, neighborhood, options, width, type Filter, type Node, type Link } from './relationships';
import { graphStyles } from './graphStyles';
import type { GraphScope } from './relationships';

type Props = {
    initial: string;
    scope?: GraphScope;
    revision?: string;
    selected: string;
    fetch: (params: Omit<RelatedRequest,'root'>) => Promise<RelatedResult>;
    select: (id:string, revision:string) => void;
    focus: (id:string) => void;
    onReady: (navigate?: (id:string,scope?:GraphScope)=>void) => void;
    open: (selector:{id:string}|{directory:Path}, revision:string) => void;
    fail: (e:unknown) => void;
};

function Icon(p:{kind:string}) {
    const icons={file:FileCode,group:Folder,external:Globe,unresolved:CircleHelp,function:Braces,method:Braces};
    const Glyph=icons[p.kind as keyof typeof icons] ?? Box;
    return <Glyph size={16}/>;
}
const nodeTitle=(n:Node)=>n.title+ (['function','method'].includes(n.kind)?'()':'');
const edgeName=(l:Link)=>l.edges[0].state==='candidate'?'inferred':l.edges[0].state;
const edgeColor=(l:Link)=>l.edges[0].state==='candidate'?tokens.accentAmber:l.edges[0].state==='confirmed'?tokens.accentBlue:tokens.fgMuted;

export function Relationships(p:Props) {
    const uid=createUniqueId();
    const [center,setCenter]=createSignal(p.initial);
    const [back,setBack]=createSignal<string[]>([]), [forward,setForward]=createSignal<string[]>([]);
    const [data,setData]=createSignal(empty());
    const [pending,setPending]=createSignal(false);
    const [depth,setDepth]=createSignal(1);
    const scoped=(scope?:GraphScope)=>scope ? new Set<Filter>([scope,'Inferred relationships']) : new Set(defaults);
    const [filters,setFilters]=createSignal(scoped(p.scope));
    const [filterOpen,setFilterOpen]=createSignal(false);
    const [expanded,setExpanded]=createSignal(new Set<string>());
    const [menu,setMenu]=createSignal<{node:Node;x:number;y:number}>();
    const [sites,setSites]=createSignal<Link>();
    const [showKey,setShowKey]=createSignal(false);
    const [list,setList]=createSignal(false);
    const [sort,setSort]=createSignal('name');
    const [zoom,setZoom]=createSignal(1);
    const [pos,setPos]=createSignal({x:0,y:0});
    const [revision,setRevision]=createSignal(p.revision);
    const [pages,setPages]=createSignal<{id:string;depth:number;cursor:string}[]>([]);
    const [error,setError]=createSignal(false);
    let request=0;
    let viewport: HTMLDivElement | undefined;
    let filterPanel: HTMLDivElement | undefined;
    let dragged: {x:number;y:number;id:number}|undefined;
    const view=createMemo(()=>neighborhood(data(),center(),filters()));
    const graph=createMemo(()=>layout(view(),center(),expanded()));
    const name=(id:string)=>data().nodes.get(id)?.title ?? 'Selection';
    const fit=(all=false)=>{
        if(!viewport || !viewport.clientWidth || !viewport.clientHeight)return;
        const {width:w,height:h}=graph();
        const z=Math.max(all?0:.75,Math.min(1.15,viewport.clientWidth/w,viewport.clientHeight/h));
        const focus=graph().boxes.find(b=>b.id===center());
        setZoom(z);
        setPos({
            x:focus&&w*z>viewport.clientWidth ? viewport.clientWidth/2-(focus.x+width/2)*z : (viewport.clientWidth-w*z)/2,
            y:(viewport.clientHeight-h*z)/2
        });
    };
    function scale(factor:number,x=viewport!.clientWidth/2,y=viewport!.clientHeight/2){
        const z=Math.max(.05,Math.min(3,zoom()*factor)), ratio=z/zoom();
        setPos(old=>({x:x+(old.x-x)*ratio,y:y+(old.y-y)*ratio}));
        setZoom(z);
    }
    const scheduleFit=()=>requestAnimationFrame(()=>fit());
    async function read(id:string, steps:number, cursor='', replace=false) {
        const epoch=++request;
        setPending(true);setError(false);setSites(undefined);setMenu(undefined);
        if(replace){setData(empty());setPages([]);setExpanded(new Set<string>());}
        try {
            const args = {id,depth:steps,direction:'both',include_candidates:true,limit:250,
                ...(revision()?{revision:revision()}:{}),...(cursor?{cursor}:{})};
            // A previous navigation may still occupy a read slot. Only retry
            // explicit admission denials and only for the current read.
            let r: RelatedResult;
            for(let attempt=0;;attempt++) {
                try { r=await p.fetch(args); break; }
                catch(e) {
                    const failure=e as {code?:string;retryable?:boolean};
                    if(failure.code!=='busy' || !failure.retryable || attempt>=4) throw e;
                    await new Promise(resolve=>setTimeout(resolve,100*(attempt+1)));
                    if(epoch!==request)return;
                }
            }
            if(epoch!==request)return;
            if(revision() && r.revision!==revision()) throw {code:'stale_revision',message:'The index changed.'};
            setRevision(r.revision);
            setData(old=>addPage(old,r));
            setPages(old=>[...old.filter(i=>i.id!==id || i.depth!==steps),...(r.next_cursor?[{id,depth:steps,cursor:r.next_cursor}]:[])]);
            scheduleFit();
        }catch(e){if(epoch===request){setError(true);p.fail(e);}}
        finally{if(epoch===request)setPending(false);}
    }
    function inspect(id:string) {
        if(revision()) p.select(id,revision()!);
    }
    function navigate(id:string, direction:'new'|'back'|'forward'='new') {
        if(center()===id)return;
        if(direction==='back'){
            setBack(v=>v.slice(0,-1));setForward(v=>[...v,center()]);
        } else {
            setBack(v=>[...v,center()].slice(-100));
            setForward(v=>direction==='new'?[]:v.slice(0,-1));
        }
        setCenter(id);p.focus(id);
        // The first click of a double click already requested this Inspect.
        if (p.selected!==id) inspect(id);
        setDepth(1);
        void read(id,1,'',true);
    }
    function expand(node:Node) {
        if(node.members){setExpanded(old=>new Set(old).add(node.id));scheduleFit();}
        else if(node.fact)void read(node.id,1);
    }
    function evidence(link: Link) {
        setShowKey(false);
        setSites(link);
        const id=evidenceIDs(link)[0];
        if(id)inspect(id);
    }
    function toggle(key:Filter,on:boolean) {
        setFilters(prev=>{const next=new Set(prev);if(on)next.add(key);else next.delete(key);return next;});
        setSites(undefined);scheduleFit();
    }
    function context(e:MouseEvent,node:Node){
        if(!node.fact)return;
        e.preventDefault(); setMenu({node,x:e.clientX,y:e.clientY});
    }
    const reveal=(n:Node)=>{
        const path=n.fact?.path;
        if(path&&revision()) p.open({directory:ancestors(path).at(-1)!},revision()!);
    };
    const groups=createMemo(()=>categories.map(category=>{
        const rows=view().links.filter(l=>l.category===category);
        const key=(l:Link)=>{
            const n=data().nodes.get(l.from===center()?l.to:l.from)!;
            return sort()==='path'?n.detail:sort()==='state'?edgeName(l):n.title;
        };
        return {category,rows:rows.sort((a,b)=>key(a).localeCompare(key(b)))};
    }).filter(g=>g.rows.length));
    const rowNode=(id:string)=>{
        const n=data().nodes.get(id)!;
        return n.fact?<button data-wash-hit class="rel-name" title={display(n.fact.path)} onClick={()=>inspect(id)}
            onDblClick={()=>navigate(id)} onContextMenu={e=>context(e,n)}>{nodeTitle(n)}</button>:<span>{nodeTitle(n)}</span>;
    };
    const closeOutside=(e:PointerEvent)=>{ if(!filterPanel?.contains(e.target as HTMLElement))setFilterOpen(false); };
    // Keep the current center, depth, navigation history, filters and list mode.
    // Only graph data and cursors belong to the previous index.
    createEffect(on(() => p.revision, next => {
        setRevision(next);
        void read(center(),depth(),'',true);
    }, {defer:true}));
    onMount(()=>{
        p.onReady((id,scope)=>{
            setFilters(scoped(scope));
            if(center()===id){inspect(id);setSites(undefined);scheduleFit();}
            else navigate(id);
        });
        document.addEventListener('pointerdown',closeOutside,true);
        void read(center(),1);
    });
    onCleanup(()=>{request++;p.onReady();document.removeEventListener('pointerdown',closeOutside,true);});
    const observe=(el:HTMLDivElement)=>{
        viewport=el;
        const ro=new ResizeObserver(()=>{if(el.clientWidth && el.clientHeight)fit();});
        ro.observe(el);
        onCleanup(()=>{ro.disconnect(); if(viewport===el)viewport=undefined;});
    };
    return <section class="rel" aria-label="Relationships explorer" onKeyDown={e=>{
        if(e.key==='Escape' && (filterOpen()||sites()||menu()||showKey())){e.stopPropagation();setFilterOpen(false);setSites(undefined);setMenu(undefined);setShowKey(false);}
    }}>
        <style>{graphStyles}</style>
        <div class="rel-tools">
            <Button variant="icon" title="Back" aria-label="Back" disabled={!back().length} onClick={()=>navigate(back().at(-1)!,'back')}><ArrowLeft size={15}/></Button>
            <Button variant="icon" title="Forward" aria-label="Forward" disabled={!forward().length} onClick={()=>navigate(forward().at(-1)!,'forward')}><ArrowRight size={15}/></Button>
            <strong title={name(center())}>{name(center())}</strong>
            <label>Depth <select aria-label="Relationship depth" value={depth()} disabled={pending()} onChange={e=>{
                const d=Number(e.currentTarget.value);setDepth(d);void read(center(),d,'',true);
            }}><option>1</option><option>2</option><option>3</option></select></label>
            <div ref={filterPanel}>
                <Button size="sm" aria-expanded={filterOpen()} onClick={()=>setFilterOpen(!filterOpen())}><SlidersHorizontal size={13}/> {filters().size===2 && filters().has('Inferred relationships') ? categories.find(c=>filters().has(c)) ?? 'Filters':'Filters'} <ChevronDown size={12}/></Button>
                <Show when={filterOpen()}><div class="rel-filters">
                    <For each={options}>{key=><Checkbox label={key} checked={filters().has(key)} onChange={v=>toggle(key,v)}/>}</For>
                    <Button size="sm" onClick={()=>{setFilters(new Set(defaults));setSites(undefined);scheduleFit();}}>Reset filters</Button>
                </div></Show>
            </div>
            <div class="rel-toggle">
                <button data-wash-hit aria-pressed={!list()} onClick={()=>setList(false)}><Network size={14}/> Graph</button>
                <button data-wash-hit aria-pressed={list()} onClick={()=>setList(true)}><List size={14}/> List</button>
            </div>
        </div>
        <Show when={pending()}><small class="rel-message" role="status">Loading relationships…</small></Show>
        <Show when={!pending() && !error() && !view().links.length}><div class="rel-message">
            {data().edges.size ? 'No matching relationships. Check Filters or load more.' : 'No relationships found for this selection.'}
        </div></Show>
        <Show when={!list()} fallback={
            <div class="rel-list">
                <label>Sort by <select aria-label="Sort relationships" value={sort()} onChange={e=>setSort(e.currentTarget.value)}>
                    <option value="name">Name</option><option value="path">Path</option><option value="state">Confidence</option>
                </select></label>
                <For each={groups()}>{group=><div>
                    <h2>{group.category} · {group.rows.length}</h2>
                    <For each={group.rows}>{l=><div class="rel-row">
                        <div>{rowNode(l.from)} → {rowNode(l.to)}</div>
                        <button data-wash-hit onClick={()=>evidence(l)} title="Inspect source evidence">{label(l)} · {edgeName(l)} ↗</button>
                        <small>{data().nodes.get(l.from===center()?l.to:l.from)?.detail}</small>
                    </div>}</For>
                </div>}</For>
            </div>}>
            <div class="rel-canvas" ref={observe} aria-label="Relationship graph"
                onPointerDown={e=>{
                    if(e.button!==0 || (e.target as Element).closest('button,.rel-hit'))return;
                    e.currentTarget.setPointerCapture(e.pointerId);
                    dragged={x:e.clientX-pos().x,y:e.clientY-pos().y,id:e.pointerId};
                }}
                onPointerMove={e=>{if(dragged?.id===e.pointerId)setPos({x:e.clientX-dragged.x,y:e.clientY-dragged.y});}}
                onLostPointerCapture={()=>dragged=undefined}
                onWheel={e=>{
                    e.preventDefault();
                    const bounds=e.currentTarget.getBoundingClientRect();
                    scale(Math.exp(-e.deltaY*.001),e.clientX-bounds.left,e.clientY-bounds.top);
                }}>
                <div class="rel-world" style={{transform:`translate(${pos().x}px,${pos().y}px) scale(${zoom()})`}}>
                    <svg width={graph().width} height={graph().height} aria-hidden="true">
                        <defs><For each={['confirmed','candidate','external','unresolved']}>{state=>
                            <marker id={uid+state} viewBox="0 0 10 10" refX="9" refY="5" markerWidth="6" markerHeight="6" orient="auto">
                                <path d="M0 0 L10 5 L0 10 Z" fill={state==='confirmed'?tokens.accentBlue:state==='candidate'?tokens.accentAmber:tokens.fgMuted}/>
                            </marker>}</For></defs>
                        <For each={graph().routes}>{l=><g>
                            <path class="rel-hit" d={l.path} fill="none" stroke="transparent" stroke-width="14" onClick={()=>evidence(l)}/>
                            <path d={l.path} stroke={edgeColor(l)} stroke-width={sites()===l?3.5:2} pointer-events="none"
                                stroke-dasharray={l.edges[0].state==='confirmed'?'none':'6 4'} fill="none" marker-end={`url(#${uid+l.edges[0].state})`}/>
                        </g>}</For>
                    </svg>
                    <For each={graph().routes}>{l=><button data-wash-hit class="rel-line" style={{left:l.x+'px',top:l.y+'px',color:edgeColor(l)}}
                        title={inferredReason(l) || name(l.edges[0].from)+' → '+name(endpointID(l))+' · '+edgeName(l)+' · Inspect evidence'}
                        onClick={()=>evidence(l)}>{label(l)}</button>}</For>
                    <For each={graph().boxes}>{n=>
                        <button data-wash-hit class="rel-node" data-kind={n.kind} data-node={n.id}
                            classList={{center:n.id===center(), selected:n.id===p.selected}}
                            style={{left:n.x+'px',top:n.y+'px',width:width+'px',height:height+'px'}}
                            title={nodeTitle(n)+'\n'+(n.fact?display(n.fact.path):n.detail)}
                            onClick={e=>{
                                if(n.members)expand(n);
                                else if(n.fact){ if(e.detail<2){setSites(undefined);inspect(n.id);} }
                                else {const l=view().links.find(l=>l.to===n.id);if(l)evidence(l);}
                            }}
                            onDblClick={()=>{if(n.fact)navigate(n.id);}}
                            onKeyDown={e=>{if(n.fact&&e.key==='Enter'&&e.shiftKey){e.preventDefault();navigate(n.id);}}}
                            onContextMenu={e=>context(e,n)}>
                            <Icon kind={n.kind}/><span><strong>{nodeTitle(n)}</strong><small>{n.detail.length>21 && n.fact ? '…/'+n.detail.split('/').slice(-2).join('/') : n.detail}</small></span>
                        </button>
                    }</For>
                </div>
            </div>
        </Show>
        <Show when={sites()}>{link=><div class="rel-sites">
            <span>{inferredReason(link()) || label(link())+' · '+edgeName(link())}</span>
            <For each={evidenceIDs(link())}>{(id,i)=>
                <button data-wash-hit aria-pressed={p.selected===id} onClick={()=>inspect(id)}>Evidence {i()+1}</button>
            }</For>
            <Button variant="icon" aria-label="Close evidence" onClick={()=>setSites(undefined)}>×</Button>
        </div>}</Show>
        <Show when={showKey()}><div class="rel-sites">
            <span><strong>Confirmed</strong> means the source shows the link directly, such as a file declaring a function.
            {' '}<strong>Inferred</strong> means the indexer found a possible match. A Go import names a package, so several files can match. A call can match a function by name and scope.</span>
            <Button variant="icon" aria-label="Close relationship guide" onClick={()=>setShowKey(false)}>×</Button>
        </div></Show>
        <div class="rel-bottom">
            <span>{view().nodes.size} nodes · {view().links.length} relationships{pages().length?' shown · Partial graph':''}</span>
            <Show when={view().links.some(l=>l.edges[0].state==='confirmed')}><span style={{color:tokens.accentBlue}}>━ Confirmed</span></Show>
            <Show when={view().links.some(l=>l.edges[0].state==='candidate')}>
                <button data-wash-hit class="rel-key" aria-expanded={showKey()} title="What does inferred mean?" onClick={()=>{setSites(undefined);setShowKey(!showKey());}}>┄ Inferred <CircleHelp size={13}/></button>
            </Show>
            <Show when={pages()[0]}>{next=><Button size="sm" disabled={pending()} onClick={()=>void read(next().id,next().depth,next().cursor)}>More results</Button>}</Show>
            <Show when={expanded().size}><Button size="sm" onClick={()=>{setExpanded(new Set<string>());scheduleFit();}}>Collapse</Button></Show>
            <Show when={!list()}><div class="rel-zoom">
                <Button variant="icon" aria-label="Zoom out" onClick={()=>scale(.82)}><Minus size={14}/></Button>
                <button data-wash-hit title="Reset zoom" onClick={()=>scale(1/zoom())}>{Math.round(zoom()*100)}%</button>
                <Button variant="icon" aria-label="Zoom in" onClick={()=>scale(1.22)}><Plus size={14}/></Button>
                <Button variant="icon" aria-label="Fit graph" title="Fit graph" onClick={()=>fit(true)}><Maximize size={14}/></Button>
            </div></Show>
        </div>
        <Show when={menu()}>{item=><Menu x={item().x} y={item().y} onDismiss={()=>setMenu(undefined)}>
            <MenuItem label="Center on this node" onClick={()=>{navigate(item().node.id);setMenu(undefined);}}/>
            <MenuItem label="Expand relationships" onClick={()=>expand(item().node)}/>
            <MenuSeparator/>
            <MenuItem label={item().node.kind==='file'?'Open in Wash':'Open in Edit'} onClick={()=>{p.open({id:item().node.id},revision()!);setMenu(undefined);}}/>
            <MenuItem label="Show folder in Files" onClick={()=>{reveal(item().node);setMenu(undefined);}}/>
        </Menu>}</Show>
    </section>;
}
function endpointID(link:Link) { return link.edges[0].to ?? link.to; }
