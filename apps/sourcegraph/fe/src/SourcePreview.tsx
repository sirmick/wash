import { For, Show, createMemo, createSignal, onCleanup } from 'solid-js';
import { Menu, MenuItem, MenuSeparator, highlightSpans, syntaxLang, syntaxColors, tokens } from '@wash/ui';
import { ChevronRight, FolderOpen } from 'lucide-solid';
import { ancestors, display } from './controller';
import type { InspectResult, Path, SourceLink } from './generated/source';
import type { GraphScope } from './relationships';

export function Breadcrumbs(props:{path:Path; open?:(dir:Path)=>void}) {
    const crumb=(p:Path)=>typeof p==='string'?p.split('/').pop():display(p);
    return <div class="sg-crumbs" aria-label="Source path">
        <For each={ancestors(props.path)}>{dir=><>
            <button data-wash-hit type="button" title={dir==='.'?'Open root in Files':display(dir)}
                aria-label={dir==='.'?'Open root in Files':'Open '+display(dir)+' in Files'}
                disabled={!props.open} onClick={()=>props.open?.(dir)}>
                {dir==='.'?<FolderOpen size={14}/>:crumb(dir)}
            </button>
            <ChevronRight size={11}/>
        </>}</For>
        <span title={display(props.path)}>{crumb(props.path)}</span>
    </div>;
}

export function sourceLines(value:InspectResult) {
    const text = typeof value.excerpt === 'string' ? value.excerpt : display(value.excerpt);
    const start = value.excerpt_range?.start;
    const target = value.location?.range;
    const lineNumbers = start && Number.isSafeInteger(start.line) && typeof value.excerpt === 'string';
    const spans = highlightSpans(text,syntaxLang(value.file?.language ?? (typeof value.location?.path==='string' ? value.location.path.split('.').pop() ?? '' : '')));
    type Run = {text:string;color?:string;marked:boolean;link?:SourceLink};
    const links = lineNumbers && !value.historical && Number.isSafeInteger(start.byte)
        ? (value.links ?? []).filter(l=>Number.isSafeInteger(l.start)&&Number.isSafeInteger(l.end)&&l.end>l.start) : [];
    let cursor = 0;
    const lines: Run[][]=[[]];
    let offset=start?.byte ?? 0;
    const encoder=new TextEncoder();
    for (const span of spans) {
        const color=span.role ? syntaxColors[span.role] : undefined;
        span.text.split('\n').forEach((piece,i)=>{
            if (i) { lines.push([]); offset++; }
            if (!piece) return;
            const end=offset+encoder.encode(piece).length;
            // Index ranges use UTF-8 bytes. Split only spans crossed by a
            // boundary, keeping each complete code point in the same run.
            const highlight=lineNumbers && target && (value.definition||value.reference) &&
                Number.isSafeInteger(target.start.byte) && Number.isSafeInteger(target.end.byte);
            const cuts=highlight ? [target!.start.byte,target!.end.byte].filter(b=>b>offset&&b<end) : [];
            while(cursor<links.length && links[cursor].end<=offset) cursor++;
            for(let i=cursor;i<links.length && links[i].start<end;i++){
                for(const b of [links[i].start,links[i].end]) if(b>offset&&b<end) cuts.push(b);
            }
            const line=lines[lines.length-1];
            const add=(s:string)=>{
                while(cursor<links.length && links[cursor].end<=offset) cursor++;
                const link=links[cursor]?.start<=offset ? links[cursor] : undefined;
                if(s)line.push({text:s,color,marked:!!highlight&&offset>=target!.start.byte&&offset<target!.end.byte,link});
            };
            if (!cuts.length) add(piece);
            else {
                let run='', at=offset;
                for(const ch of piece) {
                    if(cuts.includes(at)){add(run);run='';offset=at;}
                    run+=ch;
                    at+=encoder.encode(ch).length;
                }
                add(run);
            }
            offset=end;
        });
    }
    if(lines.length>1&&!lines.at(-1)?.length)lines.pop();
    return lines.map((runs,i)=>({runs,number:lineNumbers ? start.line+i+1 : undefined}));
}

export function SourcePreview(props:{
    value:InspectResult;
    graph:(id:string,scope?:GraphScope)=>void;
    definition:(id:string)=>void;
    signature:(id:string)=>Promise<string>;
    search:(name:string,mode:'symbols'|'text')=>void;
    open:(id:string)=>void;
}) {
    const lines=createMemo(()=>sourceLines(props.value));
    type Action = GraphScope|'graph'|'definition'|'open';
    const [menu,setMenu]=createSignal<{link:SourceLink;x:number;y:number;choose?:Action}>();
    const [signatures,setSignatures]=createSignal<Record<string,string>>({});
    let hover:ReturnType<typeof setTimeout>|undefined;
    const cancelHover=()=>clearTimeout(hover);
    onCleanup(cancelHover);
    function preview(link:SourceLink) {
        cancelHover();
        const id=link.targets?.[0]?.id;
        if(!id||link.signature||link.targets?.length!==1||signatures()[id])return;
        hover=setTimeout(async()=>{
            try{
                const signature=await props.signature(id);
                if(signature)setSignatures(previous=>({...previous,[id]:signature}));
            }catch{ /* Hover hints are optional. Keep the indexed path. */ }
        },250);
    }
    function perform(action:Action,id:string){
        setMenu(undefined);
        if(action==='open') props.open(id);
        else if(action==='definition') props.definition(id);
        else props.graph(id,action==='graph'?undefined:action);
    }
    function act(link:SourceLink,action:Action,e?:MouseEvent){
        const targets=link.targets??[];
        if(!targets.length){setMenu(undefined);props.search(link.name,'symbols');return;}
        if(targets.length===1&&!link.partial){perform(action,targets[0].id);return;}
        const anchor=(e?.currentTarget as HTMLElement|undefined)?.getBoundingClientRect();
        setMenu({link,x:anchor?.left??menu()!.x,y:anchor?.bottom??menu()!.y,choose:action});
    }
    const hint=(link:SourceLink)=>{
        const targets=link.targets??[];
        if(!targets.length)return 'No target identified. Search for '+link.name;
        const where=targets.length>1 ? targets.length+' possible definitions' : display(targets[0].path);
        const signature=targets.length===1?signatures()[targets[0].id]:undefined;
        return (link.signature || (signature?signature+'\n':'')+'Inferred call · '+where)+'\nClick for relationships · Ctrl/⌘-click for definition · Right-click for more';
    };
    return <Show when={props.value.excerpt}>
        <style>{`
        .sg .sg-crumbs{display:flex;align-items:center;gap:2px;flex-wrap:wrap;margin:8px 0;font:${tokens.type.textSm};overflow-wrap:anywhere}
        .sg .sg-crumbs button{background:transparent;border:0;color:${tokens.fgInfo};font:inherit;padding:2px;cursor:pointer;overflow-wrap:anywhere}
        .sg .sg-crumbs button:hover{text-decoration:underline}
        .sg .sg-code{font:${tokens.type.monoMd};background:${tokens.bgInset};padding:8px 0;overflow:auto;tab-size:4;white-space:pre;overflow-wrap:normal}
        .sg .sg-code .line{display:flex;padding-right:8px;box-sizing:border-box;min-height:1.5em}
        .sg .sg-code .source-text{white-space:pre-wrap;overflow-wrap:anywhere;min-width:0}
        .sg .sg-code .num{display:inline-block;min-width:3ch;padding:0 10px;text-align:right;color:${tokens.fgMuted};user-select:none}
        .sg .sg-code .target{background:${tokens.bgRowSelected};box-shadow:inset 2px 0 ${tokens.accentBlue}}
        .sg .sg-code mark{background:color-mix(in srgb,${tokens.accentBlue} 25%,transparent);color:inherit}
        .sg .sg-code button{cursor:pointer;display:inline;background:none;border:0;color:inherit;font:inherit;padding:0;text-decoration:underline dotted;text-underline-offset:3px;text-decoration-color:${tokens.fgMuted}}
        .sg .sg-code button:hover,.sg .sg-code button:focus-visible{color:${tokens.fgInfo};text-decoration:underline}
        `}</style>
        <Show when={props.value.links?.length}><small>Click an underlined name for relationships or search. Ctrl/⌘-click jumps to a definition.</small></Show>
        <pre class="sg-code" aria-label="Indexed source"><For each={lines()}>{line=>
            <span class="line" classList={{target:line.runs.some(s=>s.marked)}}>
                <span class="num" aria-hidden="true">{line.number}</span>
                <span class="source-text"><For each={line.runs}>{s=>{
                    const content=()=>s.marked?<mark>{s.text}</mark>:s.text;
                    return <span style={{color:s.color}}><Show when={s.link} fallback={content()}>{link=>
                        <button data-wash-hit title={hint(link())} onMouseEnter={()=>preview(link())} onMouseLeave={cancelHover}
                          onClick={e=>act(link(),e.ctrlKey||e.metaKey?'definition':'graph',e)}
                          onContextMenu={e=>{e.preventDefault();setMenu({link:link(),x:e.clientX,y:e.clientY});}}>{content()}</button>
                    }</Show></span>;
                }}</For></span>
            </span>
        }</For></pre>
        <Show when={props.value.truncated}><small>Excerpt truncated</small></Show>
        <Show when={menu()} keyed>{m=><Menu x={m.x} y={m.y} onDismiss={()=>setMenu(undefined)}>
            <Show when={m.choose} fallback={<Show when={m.link.targets?.length}>
                <MenuItem label="Show relationships" onClick={()=>act(m.link,'graph')}/>
                <MenuItem label="Go to definition" onClick={()=>act(m.link,'definition')}/>
                <MenuItem label="Show callers" onClick={()=>act(m.link,'Callers')}/>
                <MenuItem label="Show callees" onClick={()=>act(m.link,'Callees')}/>
                <MenuItem label="Open in Edit" onClick={()=>act(m.link,'open')}/>
                <MenuSeparator/>
            </Show>}>
                <MenuItem label={m.link.partial?'Possible definitions (first 16)':'Choose a definition'} disabled onClick={()=>{}}/>
                <For each={m.link.targets}>{node=>
                    <MenuItem label={node.name+' · '+display(node.path)} onClick={()=>perform(m.choose!,node.id)}/>
                }</For>
                <MenuSeparator/>
            </Show>
            <MenuItem label={'Find references to '+m.link.name+' in text'} onClick={()=>{setMenu(undefined);props.search(m.link.name,'text');}}/>
            <MenuItem label={'Search symbols for '+m.link.name} onClick={()=>{setMenu(undefined);props.search(m.link.name,'symbols');}}/>
        </Menu>}</Show>
    </Show>;
}
