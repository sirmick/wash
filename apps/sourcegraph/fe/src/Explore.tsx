import { For, Show, createSignal } from 'solid-js';
import { BookOpen, FileCode, Network, Braces } from 'lucide-solid';
import { Button, SearchField } from '@wash/ui';
import type { ProjectSummary, SearchHit, LanguageSummary } from './generated/source';
import { display, snippet, type Saved } from './controller';

const names:Record<string,string> = {go:'Go',typescript:'TypeScript',tsx:'TSX',javascript:'JavaScript',jsx:'JSX',cpp:'C++',c_sharp:'C#',html:'HTML',css:'CSS',json:'JSON',yaml:'YAML',toml:'TOML',xml:'XML',sql:'SQL',cmake:'CMake',gomod:'Go modules',php:'PHP',glsl:'GLSL',ini:'INI',csv:'CSV',pem:'PEM'};
const language = (lang:string) => names[lang] || (lang ? lang[0].toUpperCase()+lang.slice(1).replaceAll('_',' ') : 'Other text');
const colors = ['#54bedd','#b794ef','#648ffa','#55cca8','#e6b664','#f08598','#73cad0','#ba91b0'];
const number = (n:number) => n.toLocaleString('en-US');

export function Project(props:{summary:ProjectSummary;root:string;choose:(lang:string)=>void;read:(id:string)=>void}) {
    const [all,setAll] = createSignal(false);
    const rows = () => props.summary.languages ?? [];
    const total = (key: keyof Omit<LanguageSummary,'language'>) => rows().reduce((sum,row)=>sum+row[key],0);
    return <section class="project">
        <div class="project-title">
            <h2>{props.root.split('/').pop() || props.root}</h2>
            <Show when={props.summary.readme}>{r=>
                <Button size="sm" title="Preview project documentation" onClick={()=>props.read(r().id)}><BookOpen size={15}/> {display(r().path)}</Button>
            }</Show>
        </div>
        <div class="project-stats">
            <span><b>{number(total('files'))}</b> text files</span>
            <span><b>{number(total('lines'))}</b> total lines</span>
            <span><b>{number(total('code'))}</b> code</span>
            <span><b>{number(total('comments'))}</b> comments</span>
            <span><b>{number(total('blank'))}</b> blank</span>
            <span><b>{number(total('lines')-total('code')-total('comments')-total('blank'))}</b> other</span>
        </div>
        <div class="project-bar" aria-label="Line distribution by file type">
            <For each={rows()}>{(row,i)=><Show when={row.lines}>
                <span title={language(row.language)+' · '+number(row.lines)+' lines'} style={{background:colors[i()%colors.length],flex:row.lines}}/>
            </Show>}</For>
        </div>
        <table><thead><tr><th>File type</th><th>Files</th><th>Lines</th><th>Code</th><th>Comments</th><th>Blank</th></tr></thead>
            <tbody><For each={all()?rows():rows().slice(0,5)}>{(row,i)=>
                <tr><th scope="row"><span class="project-dot" style={{background:colors[i()%colors.length]}}/>
                    <Show when={row.language} fallback="Other text"><button data-wash-hit class="sg-link" onClick={()=>props.choose(row.language)} title={'Browse '+language(row.language)+' files'}>{language(row.language)}</button></Show>
                </th><td>{number(row.files)}</td><td>{number(row.lines)}</td>
                <td>{row.code || row.comments ? number(row.code):'—'}</td><td>{row.code || row.comments ? number(row.comments):'—'}</td><td>{number(row.blank)}</td></tr>
            }</For></tbody>
        </table>
        <Show when={rows().length>5}><button data-wash-hit class="sg-link project-more" aria-expanded={all()} onClick={()=>setAll(!all())}>{all()?'Show fewer types':'Show all file types'}</button></Show>
        <small>{number(props.summary.tests)} test files · {number(props.summary.generated)} generated · {number(props.summary.vendored)} vendored</small>
        <small>Code and comments are estimates. Other lines include documentation and data. File categories can overlap.</small>
    </section>;
}

type SearchProps = {
    state: Saved;
    summary?: ProjectSummary;
    busy: boolean;
    enabled: boolean;
    change:(patch:Partial<Saved>,submit?:boolean)=>void;
    submit:()=>void;
};
export function SearchTools(p:SearchProps) {
    const modes = ['all','symbols','files','text'] as const;
    const mode = () => p.state.mode ?? 'all';
    const labels = {all:'All',symbols:'Symbols',files:'Files',text:'Text'};
    const tips = {all:'Search source, symbols or paths',symbols:'Find a function, type or method',files:'Find a file by path',text:'Find words in file contents'};
    return <form class="search-tools" onSubmit={e=>{e.preventDefault();if(p.enabled&&!p.busy)p.submit();}}>
        <div class="controls">
            <SearchField aria-label="Search source" placeholder={tips[mode()]} wrapperStyle={{flex:1}}
                value={p.state.query} onInput={e=>p.change({query:e.currentTarget.value})}/>
            <Button type="submit" disabled={!p.enabled||p.busy}>Search</Button>
        </div>
        <div class="controls">
            <div class="modes" role="group" aria-label="Search mode"><For each={modes}>{m=>
                <button data-wash-hit type="button" aria-pressed={mode()===m} onClick={()=>p.change({mode:m,symbolKind:''},true)}>{labels[m]}</button>
            }</For></div>
            <select aria-label="Language" value={p.state.language||''} onChange={e=>p.change({language:e.currentTarget.value},true)}>
                <option value="">All languages</option>
                <For each={p.summary?.languages?.filter(l=>l.language)}>{row=><option value={row.language} selected={row.language===p.state.language}>{language(row.language)}</option>}</For>
            </select>
            <Show when={mode()==='symbols'}>
                <select aria-label="Symbol kind" value={p.state.symbolKind||''} onChange={e=>p.change({symbolKind:e.currentTarget.value},true)}>
                    <option value="">All kinds</option>
                    <For each={p.summary?.symbol_kinds}>{kind=><option value={kind} selected={p.state.symbolKind===kind}>{kind}</option>}</For>
                </select>
            </Show>
            <input aria-label="Path prefix" placeholder="Path prefix" value={p.state.prefix||''} onInput={e=>p.change({prefix:e.currentTarget.value})}/>
            <Show when={p.state.language||p.state.symbolKind||p.state.prefix}>
                <button data-wash-hit class="sg-link" type="button" onClick={()=>p.change({language:'',prefix:'',symbolKind:''},true)}>Clear filters</button>
            </Show>
        </div>
    </form>;
}

export function Hit(props:{hit:SearchHit;query:string;select:(id:string)=>void;related:(id:string)=>void;open:(id:string)=>void}) {
    const hit=()=>props.hit;
    const symbol=()=>hit().kind==='symbol' ? hit().symbols?.[0] : undefined;
    const path=()=>display(hit().location?.path);
    return <article class="sg-hit">
        <div class="hit-header">
            <Show when={symbol()} fallback={<FileCode size={15}/>}><Braces size={15}/></Show>
            <button data-wash-hit class="sg-link hit-title" onClick={()=>props.select(hit().id)}>{symbol()?.name || path() || hit().commit}</button>
            <Show when={symbol()}>{s=><small>{s().kind}</small>}</Show>
            <div class="hit-actions">
                <Button variant="ghost" size="sm" onClick={()=>props.related(hit().file_id || hit().id)}><Network size={13}/> Related</Button>
                <Button variant="ghost" size="sm" onClick={()=>props.open(hit().id)}>Open file</Button>
            </div>
        </div>
        <Show when={symbol()}>{s=><small>{path()} · Line {s().line}</small>}</Show>
        <Show when={hit().kind==='file'&&hit().symbols?.length}>
            <div class="hit-outline"><For each={hit().symbols}>{s=>
                <button data-wash-hit onClick={()=>props.related(s.id)} title={'Show relationships for '+s.name}><span>{s.kind}</span> {s.name}</button>
            }</For></div>
        </Show>
        <Show when={hit().excerpt}><pre class="search-snippet">{snippet(hit().excerpt,props.query)}</pre></Show>
    </article>;
}
