#!/usr/bin/env python3
"""Real same-module candidate ambiguity/invalidation; synthetic sources only."""
import argparse,json,pathlib,sys
from driver import Candidate,Recorder,save,sha,require,meta,git

def main():
    ap=argparse.ArgumentParser();ap.add_argument('--base',type=pathlib.Path,required=True);ap.add_argument('--output',type=pathlib.Path,required=True);a=ap.parse_args()
    require(not a.output.exists(),'Fresh synthetic output required');a.output.mkdir(parents=True);root=a.output/'source';(root/'lib').mkdir(parents=True)
    (root/'go.mod').write_text('module example.invalid/qa\n\ngo 1.26\n')
    (root/'main.go').write_text('package main\nimport "example.invalid/qa/lib"\nfunc Caller() int { return lib.Target() }\n')
    (root/'lib/one.go').write_text('package lib\nfunc Target() int { return 1 }\n')
    cfg=json.loads((a.base/'candidate.json').read_text())
    for key in ('binary','helper'):require(sha(pathlib.Path(cfg[key]).read_bytes())==cfg[key+'_sha256'],'Wrong artifact')
    rec=Recorder(a.output);c=Candidate(rec,cfg['binary'],cfg['helper']);index=a.output/'index.sqlite';reports=[];caller_hash=sha((root/'main.go').read_bytes());old_targets=set()
    for phase,want in [('unique',1),('ambiguous',2),('renamed',1),('deleted',0)]:
        if phase=='ambiguous':(root/'lib/two.go').write_text('package lib\nfunc Target() int { return 2 }\n')
        if phase=='renamed':(root/'lib/two.go').write_text('package lib\nfunc Other() int { return 2 }\n')
        if phase=='deleted':(root/'lib/one.go').unlink()
        scan=c.query('scan',root,index,{'verify':True});revision=meta(scan,root);export=c.export(root,index)
        require(sha((root/'main.go').read_bytes())==caller_hash,'Caller was edited')
        caller=next(d for f in export['files'] if f['file']['path']=='main.go' for d in (f['definitions'] or []) if d['name']=='Caller')
        target_ids={d['id'] for f in export['files'] for d in (f['definitions'] or []) if d['name']=='Target'}
        edges=[e for e in export['resolution']['edges'] if e['from']==caller['id'] and e['kind']=='calls']
        require(not any(e['state']=='confirmed' for e in edges),'Syntax candidates were promoted to confirmed calls')
        candidates=[e for e in edges if e['state']=='candidate']
        require(len(target_ids)==want and {e['to'] for e in candidates}==target_ids,'Wrong target candidate set after '+phase)
        if want==0:require(edges and all(e['state']=='unresolved' and not e.get('to') for e in edges),'Deleted target did not become unresolved')
        require(not any(e.get('to') in old_targets-target_ids for e in edges),'Stale target edge survived')
        related=c.query('related',root,index,{'id':caller['id'],'direction':'outgoing','depth':1,'include_candidates':True,'revision':revision,'limit':100})
        meta(related,root,revision);require({e['id'] for e in related['edges'] if e['kind']=='calls'}=={e['id'] for e in edges},'Related omits persisted candidate/unresolved facts')
        default=c.query('related',root,index,{'id':caller['id'],'direction':'outgoing','depth':1,'include_candidates':False,'revision':revision,'limit':100})
        require(not any(e['state']=='candidate' for e in default['edges']),'Default query exposed candidates as ordinary relationships')
        clean=a.output/'clean'/phase/'index.sqlite';require(c.query('scan',root,clean,{'verify':True}) is not None,'Clean scan failed')
        require(c.export(root,clean)==export,'Clean/incremental differs after '+phase)
        require(c.export(root,index,True)==export,'GC changes ambiguity facts')
        reports.append({'phase':phase,'status':'PASS','revision':revision,'caller':caller,'caller_content':caller_hash,'target_ids':sorted(target_ids),'call_edges':edges,'source_manifest':{p.relative_to(root).as_posix():sha(p.read_bytes()) for p in root.rglob('*') if p.is_file()}})
        old_targets|=target_ids;save(a.output/'report.json',{'status':'PASS' if phase=='deleted' else 'RUNNING','product':cfg['source_commit'],'driver':git(pathlib.Path(__file__).parent,'rev-parse','HEAD').decode().strip(),'phases':reports,'note':'Duplicate Go definitions are intentionally not compiled. Checks establish syntax candidates and uncertainty, never compiler resolution.'})
    print('same-module ambiguity/edit/delete PASS')
if __name__=='__main__':main()
