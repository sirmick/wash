import { For, Show, createMemo } from 'solid-js';
import { highlightSpans, syntaxLang, syntaxColors, tokens } from '@wash/ui';
import { ChevronRight, FolderOpen } from 'lucide-solid';
import { ancestors, display } from './controller';
import type { InspectResult, Path } from './generated/source';

export function Breadcrumbs(props:{path:Path; open?:(dir:Path)=>void}) {
    const crumb=(p:Path)=>typeof p==='string'?p.split('/').pop():display(p);
    return <div class="sg-crumbs" aria-label="Source path">
        <For each={ancestors(props.path)}>{dir=><>
            <button type="button" title={dir==='.'?'Open root in Files':display(dir)}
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
    type Run = {text:string;color?:string;marked:boolean};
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
            const line=lines[lines.length-1];
            const add=(s:string)=>{if(s)line.push({text:s,color,marked:!!highlight&&offset>=target!.start.byte&&offset<target!.end.byte});};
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

export function SourcePreview(props:{value:InspectResult}) {
    const lines=createMemo(()=>sourceLines(props.value));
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
        `}</style>
        <pre class="sg-code" aria-label="Indexed source"><For each={lines()}>{line=>
            <span class="line" classList={{target:line.runs.some(s=>s.marked)}}>
                <span class="num" aria-hidden="true">{line.number}</span>
                <span class="source-text"><For each={line.runs}>{s=><span style={{color:s.color}}>{s.marked?<mark>{s.text}</mark>:s.text}</span>}</For></span>
            </span>
        }</For></pre>
        <Show when={props.value.truncated}><small>Excerpt truncated</small></Show>
    </Show>;
}
