import { describe, expect, it } from 'vitest';
import { addPage, defaults, empty, evidenceIDs, inferredReason, layout, linkLabel, neighborhood, type Link } from './relationships';
import { sourceLines } from './SourcePreview';
import type { Edge, InspectResult, RelatedResult } from './generated/source';

const call=(from:string,to:string,id=from+to):Edge=>({id,from,to,kind:'calls',state:'candidate',
    provenance:{method:'syntax',version:'test',evidence:[id]}});
function graph(edges: Edge[]) {
    const ids = new Set(edges.flatMap(e=>[e.from, ...(e.to?[e.to]:[])]));
    const nodes = [...ids].map(id=>({id,name:id,kind:'function',path:'apps/'+id+'/main.go'}));
    return addPage(empty(), {nodes,edges} as RelatedResult);
}
describe('relationship layout',()=>{
    it('counts distinct import sites separately from possible Go files',()=>{
        const edges=Array.from({length:26},(_,i)=>({...call('main','sdk'+i),kind:'imports',
            provenance:{method:'syntax',version:'test',evidence:['import-a']}}));
        const link: Link = {from:'main',to:'sdk',category:'Imports',edges};
        expect(linkLabel(link)).toBe('imports');
        expect(inferredReason(link)).toContain('1 import · 26 possible files');
        expect(evidenceIDs(link)).toEqual(['import-a']);
        edges[0].provenance.evidence=['import-b'];
        expect(linkLabel(link)).toBe('imports ×2');
    });
    it('retains recursion, both directions and distinct evidence without duplicating nodes',()=>{
        const d=graph([call('a','b'),call('b','a'),call('b','b'),call('a','b','second')]);
        const v=neighborhood(d,'a',defaults);
        const result=layout(v,'a',new Set());
        expect(result.boxes).toHaveLength(2);
        expect(result.routes).toHaveLength(3);
        expect(result.routes.find(l=>l.from==='a')?.edges.map(e=>e.id)).toEqual(['ab','second']);
        expect(result.routes.every(l=>!l.path.includes('NaN'))).toBe(true);
        const onlyIn=new Set(defaults);
        onlyIn.delete('Callees');
        expect(neighborhood(d,'a',onlyIn).links.map(l=>l.from)).toEqual(['b']);
    });
    it('groups many packages under a parent and expands without dropping any edge',()=>{
        const d=graph(Array.from({length:25},(_,i)=>call('caller'+i,'main')));
        const v=neighborhood(d,'main',defaults);
        const folded=layout(v,'main',new Set());
        const group=folded.boxes.find(n=>n.members)!;
        expect(group.members).toHaveLength(25);
        expect(folded.routes[0].edges).toHaveLength(25);
        const open=layout(v,'main',new Set([group.id]));
        expect(open.boxes).toHaveLength(26);
        expect(open.routes).toHaveLength(25);
    });
    it('keeps unresolved names opt-in and separate, and removes disconnected descendants',()=>{
        const d=graph([call('a','b'),call('b','c'),...['x','y'].map(id=>({...call('a','',id),state:'unresolved',external_target:'run'}))]);
        expect(neighborhood(d,'a',defaults).nodes.size).toBe(3);
        const f=new Set(defaults);
        f.delete('Inferred relationships');f.add('Unresolved references');
        const v=neighborhood(d,'a',f);
        expect(v.nodes.size).toBe(3);
        expect(v.nodes.has('c')).toBe(false);
        expect(v.links.every(l=>l.edges[0].state==='unresolved')).toBe(true);
    });
});
it('highlights a UTF-8 byte range after a non-BMP character at the actual source line',()=>{
    const code='// before\r\n  /* 😀 */ run(42)';
    const offset=100;
    const start=offset+new TextEncoder().encode(code.split('run')[0]).length;
    const lines=sourceLines({file:{language:'go'},excerpt:code,excerpt_range:{start:{line:9,byte:offset}},
        reference:{written_target:'run'}, location:{range:{start:{byte:start},end:{byte:start+3}}}} as InspectResult);
    expect(lines.map(l=>l.number)).toEqual([10,11]);
    expect(lines[1].runs.filter(s=>s.marked).map(s=>s.text).join('')).toBe('run');
});
