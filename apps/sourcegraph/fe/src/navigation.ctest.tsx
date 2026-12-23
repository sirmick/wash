import { render,cleanup,fireEvent,screen } from '@solidjs/testing-library';
import { afterEach,expect,it,vi } from 'vitest';
import { SourcePreview } from './SourcePreview';
import type { InspectResult, RelatedNode } from './generated/source';

afterEach(cleanup);
const target = (id:string):RelatedNode => ({id,kind:'function',name:'run',path:id+'.go'});
function preview(targets:RelatedNode[]){
    const graph=vi.fn(),definition=vi.fn(),search=vi.fn();
    const body='// 😀\r\n  run()';
    const start=400+new TextEncoder().encode(body.split('run')[0]).length;
    const value={excerpt:body,file:{language:'go'},excerpt_range:{start:{byte:400,line:3}},
        links:[{start,end:start+3,name:'run',kind:'call',state:'candidate',targets}]} as InspectResult;
    const ui=render(()=><SourcePreview value={value} graph={graph} definition={definition} search={search} signature={async()=>''} open={vi.fn()}/>);
    return {graph,definition,search,button:ui.getByRole('button',{name:'run'})};
}
it('uses exact byte offsets and routes clicks and modifier clicks independently',()=>{
    const {graph,definition,button}=preview([target('a')]);
    fireEvent.click(button);
    expect(graph).toHaveBeenCalledWith('a',undefined);
    fireEvent.click(button,{ctrlKey:true});
    expect(definition).toHaveBeenCalledWith('a');
    expect(graph).toHaveBeenCalledTimes(1);
});
it('asks which matching definition to follow and preserves the chosen action',()=>{
    const {graph,definition,button}=preview([target('a'),target('b')]);
    fireEvent.click(button,{metaKey:true});
    expect(definition).not.toHaveBeenCalled();
    fireEvent.click(screen.getByText('run · b.go'));
    expect(definition).toHaveBeenCalledWith('b');
    expect(graph).not.toHaveBeenCalled();
});
it('offers a search for an unresolved call without creating a graph target',()=>{
    const {graph,definition,search,button}=preview([]);
    fireEvent.click(button);
    expect(search).toHaveBeenCalledWith('run','symbols');
    expect(graph).not.toHaveBeenCalled();
    expect(definition).not.toHaveBeenCalled();
});
