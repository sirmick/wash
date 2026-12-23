import type { Edge, RelatedNode, RelatedResult } from './generated/source';
import { display } from './controller';

export const categories = ['Callers', 'Callees', 'Imports', 'Imported by', 'Contains', 'Defined in'] as const;
export type Category = typeof categories[number];
export type GraphScope = 'Callers' | 'Callees';
export const options = [...categories, 'Inferred relationships', 'Unresolved references', 'External dependencies'] as const;
export type Filter = typeof options[number];
export const defaults = new Set<Filter>([...categories, 'Inferred relationships']);

export type Node = {
    id: string;
    title: string;
    detail: string;
    kind: string;
    fact?: RelatedNode;
    members?: string[];
};
export type Link = { from: string; to: string; edges: Edge[]; category: Category };
// A single Go import can produce an edge to every file in its package.
export const evidenceIDs = (link: Link) => [...new Set(link.edges.flatMap(e => e.provenance.evidence ?? []))];
export function linkLabel(link: Link) {
    const kind = link.edges[0].kind;
    const count = kind === 'imports' ? evidenceIDs(link).length : link.edges.length;
    return kind + (count > 1 ? ' ×' + count : '');
}
export function inferredReason(link: Link) {
    const edge = link.edges[0];
    if (edge.state !== 'candidate') return '';
    if (edge.kind === 'imports') {
        const files = new Set(link.edges.map(e => e.to)).size;
        const count = evidenceIDs(link).length;
        const summary = files > 1 ? `${count} ${count === 1 ? 'import' : 'imports'} · ${files} possible files. ` : '';
        return summary + 'Go imports a package. The indexer can’t tell which files this code uses.';
    }
    return 'The call matches a function by name and scope. Its target hasn’t been checked by a compiler.';
}
export type Data = {nodes: Map<string, Node>; edges: Map<string, Edge>};
export const empty = (): Data => ({nodes: new Map(), edges: new Map()});

export function describe(fact: RelatedNode): Node {
    const path = display(fact.path);
    const slash = path.lastIndexOf('/');
    const file = path.slice(slash + 1);
    const prefix = fact.package && fact.package !== 'main' ? fact.package + '.' : '';
    const title = fact.name ? prefix + fact.name : file;
    return {id: fact.id, title, detail: fact.name ? path : path.slice(0, slash < 0 ? 0 : slash) || 'Project root', kind: fact.kind, fact};
}

// Keep separate unresolved sites. Equal spelling does not establish identity.
const endpoint = (edge: Edge) => edge.to || (edge.state === 'external'
    ? 'external:' + edge.external_target : 'unresolved:' + edge.id);

export function addPage(data: Data, page: RelatedResult): Data {
    const edges = new Map(data.edges), nodes = new Map(data.nodes);
    for (const n of page.nodes ?? []) nodes.set(n.id, describe(n));
    for (const e of page.edges ?? []) {
        edges.set(e.id, e);
        if (!e.to) {
            const id = endpoint(e);
            nodes.set(id, {id, title: e.external_target || 'Unknown target', kind:e.state,
                detail: e.state === 'external' ? 'External dependency' : 'Unresolved reference'});
        }
    }
    return {nodes, edges};
}

function distances(center: string, edges: Edge[]) {
    const adj = new Map<string, Set<string>>();
    const join = (from:string, to:string) => {
        if (!adj.has(from)) adj.set(from,new Set());
        adj.get(from)!.add(to);
    };
    for (const e of edges) {
        join(e.from,endpoint(e));
        join(endpoint(e),e.from);
    }
    const distance = new Map([[center,0]]);
    for (const [id, n] of distance) {
        for (const other of adj.get(id) ?? []) if (!distance.has(other)) distance.set(other,n+1);
    }
    return distance;
}

// Resolve direction relative to the nearest end of the edge, including at
// deeper levels. Never reverse the actual endpoints to simplify the drawing.
function category(e: Edge, distance: Map<string,number>): Category {
    const outgoing = (distance.get(e.from) ?? Infinity) <= (distance.get(endpoint(e)) ?? Infinity);
    if (e.kind === 'calls') return outgoing ? 'Callees' : 'Callers';
    if (e.kind === 'imports') return outgoing ? 'Imports' : 'Imported by';
    return outgoing ? 'Contains' : 'Defined in';
}

export function neighborhood(data: Data, center: string, filters: Set<Filter>) {
    const all = [...data.edges.values()];
    const distance = distances(center,all);
    const keep = all.filter(e => filters.has(category(e,distance)) &&
        (e.state !== 'candidate' || filters.has('Inferred relationships')) &&
        (e.state !== 'external' || filters.has('External dependencies')) &&
        (e.state !== 'unresolved' || filters.has('Unresolved references')));
    const reachable = distances(center,keep);
    const nodes = new Map<string, Node>();
    for (const id of reachable.keys()) {
        const n = data.nodes.get(id);
        if (n) nodes.set(id,n);
    }
    const links: Link[] = [];
    for (const e of keep) {
        if (nodes.has(e.from) && nodes.has(endpoint(e)))
            links.push({from:e.from,to:endpoint(e),edges:[e],category:category(e,distance)});
    }
    return {nodes,links,reachable};
}

export const width = 172, height = 62;
const gap = 106, row = height + 24, pad = 36;
export type Box = Node & {x:number;y:number};
export type Route = Link & {path:string;x:number;y:number};

// An undirected breadth-first walk assigns distance once, even in a cycle.
// Put incoming neighbors on the left and outgoing neighbors on the right.
export function layout(view: ReturnType<typeof neighborhood>, center:string, expanded:Set<string>) {
    const levels = new Map([[center,0]]);
    const parent = new Map<string,string>();
    for (const l of view.links) {
        const a=view.reachable.get(l.from)!, b=view.reachable.get(l.to)!;
        if (a !== b) parent.set(a < b ? l.to : l.from,a < b ? l.from : l.to);
    }
    for (const [id,d] of view.reachable) {
        if (!d) continue;
        const p=parent.get(id)!;
        const side = d===1 ? (view.links.some(l=>l.from===center && l.to===id) ? 1 : -1) : Math.sign(levels.get(p) ?? 1);
        levels.set(id,side*d);
    }

    const columns = new Map<number,Node[]>(), replacement = new Map<string,string>();
    const directory=(n:Node)=>n.fact ? display(n.fact.path).split('/').slice(0,-1).join('/') || '.' : n.detail;
    // Fold an exact package first. For a fan-in across many packages (e.g.
    // apps/*/be/cmd calling sdk.Main), fold their shared parent as well.
    function fold(col:number, members:Node[], depth:number):Node[] {
        if(members.length<=5) return members;
        const directories = members.map(directory);
        const split = new Set(directories).size > 8;
        const buckets = new Map<string,Node[]>();
        members.forEach((node,i)=>{
            const key=split ? directories[i].split('/').slice(0,depth).join('/') : directories[i];
            if (!buckets.has(key)) buckets.set(key,[]);
            buckets.get(key)!.push(node);
        });
        const result:Node[]=[];
        for (const [path,items] of buckets) {
            const id='group:'+col+'|'+path;
            if (items.length<=5) { result.push(...items); continue; }
            if(expanded.has(id)){
                if(split && items.some(v=>directory(v)!==path) && depth<16) {
                    result.push(...fold(col,items,depth+1));
                } else result.push(...items);
                continue;
            }
            result.push({id,title:path==='.'?'Project root':path,detail:items.length+' nodes · Expand',kind:'group',members:items.map(m=>m.id)});
            for (const m of items) replacement.set(m.id,id);
        }
        return result;
    }
    for (const n of view.nodes.values()) {
        const col=levels.get(n.id)!;
        if(!columns.has(col))columns.set(col,[]);
        columns.get(col)!.push(n);
    }
    for(const [col,members] of columns)columns.set(col,fold(col,members,1));
    const left=Math.min(0,...columns.keys()),right=Math.max(0,...columns.keys());
    const h=Math.max(1,...[...columns.values()].map(c=>c.length))*row + pad*2;
    const boxes=new Map<string,Box>();
    for (const [col,nodes] of columns) {
        nodes.sort((a,b)=>a.detail.localeCompare(b.detail)||a.title.localeCompare(b.title)||a.id.localeCompare(b.id));
        nodes.forEach((n,i)=>boxes.set(n.id,{...n,x:pad+(col-left)*(width+gap),y:(h-height)/2+(i-(nodes.length-1)/2)*row}));
    }
    const combined = new Map<string, Link>();
    for (const l of view.links) {
        const from = replacement.get(l.from) ?? l.from, to = replacement.get(l.to) ?? l.to;
        if (from===to && replacement.has(l.from)) continue;
        const key=JSON.stringify([from,to,l.edges[0].kind,l.edges[0].state]);
        const existing=combined.get(key);
        if (existing) existing.edges.push(...l.edges);
        else combined.set(key,{...l,from,to,edges:[...l.edges]});
    }
    const routes: Route[]=[];
    const counts=new Map<string,number>();
    for (const l of combined.values()) {
        const a=boxes.get(l.from)!,b=boxes.get(l.to)!;
        const same=a.x===b.x;
        const rightward=b.x>=a.x;
        const ax=a.x+(rightward?width:0), bx=b.x+(same||!rightward?width:0);
        const key=JSON.stringify([a.id,b.id].sort());
        const k=counts.get(key)??0;
        counts.set(key,k+1);
        const offset=(k%2===0?-1:1)*Math.ceil(k/2)*19;
        const ay=a.y+height/2+offset, by=b.y+height/2+offset;
        const bend=same?ax+42: (ax+bx)/2;
        const path=a===b ? `M${ax},${ay-12} c48,-25 48,49 0,24`
            :`M${ax},${ay} C${bend},${ay} ${bend},${by} ${bx},${by}`;
        const nearFrom=Math.abs(levels.get(l.edges[0].from)!) > Math.abs(levels.get(endpoint(l.edges[0]))!);
        // Labels sit beside the outer endpoint to keep a high-degree hub clear.
        const t=same?0.5:nearFrom?0.32:0.68;
        const y=ay+(by-ay)*t*t*(3-2*t);
        const x=same?ax+32:ax*(1-t)**3 + 3*bend*t*(1-t) + bx*t**3;
        routes.push({...l,path,x,y});
    }
    return {boxes:[...boxes.values()],routes,width:2*pad+width+(right-left)*(width+gap)+
        (routes.some(l=>boxes.get(l.from)?.x===boxes.get(l.to)?.x)?90:0),height:h};
}
