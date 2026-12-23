#!/usr/bin/env python3
"""Sequential, checkpoint-friendly final M1 execution on one explicit reviewed product."""
import argparse,json,pathlib,sys
from driver import Candidate,Recorder,QA,clean_output,corpus_project,preflight,provenance,save,sha,require,git,meta,raw,inspect_evidence
import supplement
PRODUCT='a8d5c42a1bca33e10bf0629ad6ae71c88a1e3d83'

def prefix_check(candidate,root,index,inventory,folder):
    path='cmd/promtool/testdata/rules_large.yml';data=(root/path).read_bytes()
    exported=candidate.export(root,index);facts=next(f for f in exported['files'] if f['file']['path']==path)
    require(facts['file']['disposition']=='text_only','Accepted-prefix file is not text_only')
    require(facts['file']['content']==sha(data) and facts['file']['size']==len(data),'Prefix fallback lost original bytes')
    require(any(d['code']=='parse_accepted_prefix' and d['severity']=='warning' for d in facts['diagnostics']),'Missing explicit accepted-prefix warning')
    require(not facts['definitions'] and not facts['references'] and not facts['scopes'],'Prefix fallback invented syntax facts')
    status=candidate.query('status',root,index,{});revision=meta(status,root)
    hits=candidate.query('search',root,index,{'text':'job10000','path_prefix':path,'revision':revision,'limit':100});meta(hits,root,revision)
    matched=[]
    for hit in hits['hits']:
        inspected=inspect_evidence(candidate,root,index,hit['id'],revision,inventory)
        span=inspected['excerpt_range'];text=raw(inspected['excerpt'])
        if b'job10000' in text and span['end']['byte']==len(data):matched.append({'id':hit['id'],'range':span,'content':inspected['location']['content']})
    require(bool(matched),'Suffix beyond accepted parse prefix is not searchable/inspectable exactly through EOF')
    result={'status':'PASS','path':path,'bytes':len(data),'sha256':sha(data),'disposition':facts['file']['disposition'],'diagnostics':facts['diagnostics'],'capabilities':facts['capabilities'],'suffix_query':'job10000','witnesses':matched,'revision':revision}
    save(folder/'prefix-check.json',result);candidate.rec.check('Prometheus accepted-prefix full text and EOF Inspect',True,result)
    return result

def main():
    ap=argparse.ArgumentParser();ap.add_argument('action',choices=['prepare','batch']);ap.add_argument('--base',type=pathlib.Path,required=True);ap.add_argument('--module',type=pathlib.Path);ap.add_argument('--projects');ap.add_argument('--label');a=ap.parse_args()
    lock=json.loads((QA/'corpus.lock.json').read_text());plan=json.loads((QA/'preparation/run-manifest.json').read_text())
    if a.action=='prepare':
        require(a.module is not None,'Explicit module required');base=clean_output(a.base);rec=Recorder(base,600)
        inventories,roots=preflight(plan,lock)
        save(base/'roots.json',{k:str(v) for k,v in roots.items()})
        for id,inventory in inventories.items():save(base/'source-inventory'/(id+'.json'),inventory)
        row,_=rec.command('seed-integrity',[sys.executable,str(QA/'validate_pack.py'),'--roots',str(base/'roots.json')]);require(row['exit']==0,'Seed pack failed')
        cfg=provenance(rec,a.module,PRODUCT);save(base/'final-plan.json',{'product':PRODUCT,'driver':git(QA,'rev-parse','HEAD').decode().strip(),'projects':[p['id'] for p in lock['projects']],'status':'prepared; no scans yet'})
        print(json.dumps(cfg));return 0
    base=a.base;cfg=json.loads((base/'candidate.json').read_text());require(cfg['source_commit']==PRODUCT,'Wrong final product')
    for key in ('binary','helper'):require(sha(pathlib.Path(cfg[key]).read_bytes())==cfg[key+'_sha256'],'Artifact changed')
    require(a.projects and a.label and '/' not in a.label and a.label not in ('.','..'),'Explicit safe batch label/projects required')
    selected=a.projects.split(',');require(len(set(selected))==len(selected) and set(selected)<={p['id'] for p in lock['projects']},'Invalid project selection')
    folder=base/'batches'/a.label;require(not folder.exists(),'Batch already exists');folder.mkdir(parents=True);rec=Recorder(folder,1800);candidate=Candidate(rec,cfg['binary'],cfg['helper'])
    inventories,roots=preflight(plan,lock);cases=[json.loads(s) for s in (QA/'cases.seed.jsonl').read_text().splitlines()];results=[]
    for id in selected:
        p=next(p for p in lock['projects'] if p['id']==id);root=roots[id];index=base/'indexes'/id/'index.sqlite';project_folder=folder/id;project_folder.mkdir()
        row={'project':id,'root':str(root),'index':str(index),'product':PRODUCT,'driver':git(QA,'rev-parse','HEAD').decode().strip()}
        try:
            require(not index.exists(),'Final source index already exists; do not rebuild away evidence')
            smoke=corpus_project(candidate,p,root,index,inventories[id],cases);save(project_folder/'primary.json',smoke)
            require(smoke['status']=='PASS','Primary retrieval/refresh checks failed')
            if id=='prometheus':row['prefix']=prefix_check(candidate,root,index,inventories[id],project_folder)
            extra=supplement.project(candidate,id,root,index,project_folder,cases);require(extra['status']=='PASS','Supplemental checks failed')
            maintenance=base/'maintenance'/id
            executed,command_folder=rec.command(id+'-clean-maintenance',[sys.executable,str(QA/'integration/maintenance.py'),'--run',str(base),'--output',str(maintenance),'--project',id])
            require(executed['exit']==0,'Clean/incremental/GC failed: '+str(command_folder))
            maintained=json.loads((maintenance/'report.json').read_text())[0];require(maintained['status']=='PASS','Maintenance result failed')
            row.update(status='PASS',revision=maintained['revision'],root_identity=extra['root_identity'],index_bytes=maintained['index_bytes'],primary=str(project_folder/'primary.json'),supplement=str(project_folder/'result.json'),maintenance=str(maintenance/'report.json'))
        except Exception as e:row.update(status='FAIL',error=type(e).__name__+': '+str(e))
        results.append(row);save(folder/'report.json',{'status':'FAIL' if any(r['status']=='FAIL' for r in results) else 'PASS','product':cfg,'results':results});print(id,row['status'],row.get('error',''),flush=True)
    preflight(plan,lock)
    return int(any(r['status']=='FAIL' for r in results))
if __name__=='__main__':sys.exit(main())
