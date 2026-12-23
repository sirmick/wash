#!/usr/bin/env python3
"""Final all-eight evidence aggregation; requires completed passing batches/gates."""
import argparse,json,pathlib,re,sys
from driver import Candidate,Recorder,QA,sha,save,require,git,preflight,raw,meta
from retest_refresh import capture

def main():
    ap=argparse.ArgumentParser();ap.add_argument('--base',type=pathlib.Path,required=True);ap.add_argument('--output',type=pathlib.Path,required=True);a=ap.parse_args()
    require(not a.output.exists(),'Fresh summary directory required');a.output.mkdir(parents=True);rec=Recorder(a.output,600)
    cfg=json.loads((a.base/'candidate.json').read_text());require(cfg['source_commit']=='a8d5c42a1bca33e10bf0629ad6ae71c88a1e3d83','Wrong final candidate')
    for key in ('binary','helper'):require(sha(pathlib.Path(cfg[key]).read_bytes())==cfg[key+'_sha256'],'Artifact changed')
    build_info_paths=list(a.base.glob('commands/*-built-binary-info/stdout'));require(len(build_info_paths)==1,'Expected retained Go build info');build_info=build_info_paths[0].read_text();cgo=re.search(r'CGO_ENABLED=(\d)',build_info)
    candidate=Candidate(rec,cfg['binary'],cfg['helper']);lock=json.loads((QA/'corpus.lock.json').read_text());plan=json.loads((QA/'preparation/run-manifest.json').read_text());inventories,roots=preflight(plan,lock)
    cases=[json.loads(s) for s in (QA/'cases.seed.jsonl').read_text().splitlines()];reviews={c['id']:c for c in json.loads((QA/'preparation/seed-review.json').read_text())}
    extras=json.loads((a.base/'extra-gates-2/report.json').read_text());require(extras['status']=='PASS' and extras['product']==cfg['source_commit'],'Final extra gates incomplete')
    completed={}
    for p in a.base.glob('batches/*/report.json'):
        batch=json.loads(p.read_text());require(batch['status']=='PASS','Failed project batch '+str(p))
        for r in batch['results']:
            require(r['project'] not in completed,'Duplicate final project result');require(r['status']=='PASS','Project incomplete');completed[r['project']]=(p.parent,r)
    require(set(completed)=={p['id'] for p in lock['projects']},'Not all eight final projects complete')
    rows=[];seed_rows=[]
    for p in lock['projects']:
        id=p['id'];folder,done=completed[id];root=roots[id];index=pathlib.Path(done['index']);primary=json.loads(pathlib.Path(done['primary']).read_text());extra=json.loads(pathlib.Path(done['supplement']).read_text());maintenance=json.loads(pathlib.Path(done['maintenance']).read_text())[0]
        require(primary['status']==extra['status']==maintenance['status']=='PASS','Missing passing project gate')
        status=candidate.query('status',root,index,{});revision=meta(status,root);require(status['indexed'] and revision==done['revision'],'Final index revision drift')
        project_cases=[c for c in cases if c['project']==id]
        first=next(e for c in project_cases for e in c['evidence'] if e['commit']==p['commit'])
        terms=' '.join(dict.fromkeys(re.findall(r'[A-Za-z_][A-Za-z_0-9]*',first['anchor'])))
        request={'text':terms,'path_prefix':first['path'],'revision':revision,'limit':100};search=candidate.query('search',root,index,request);meta(search,root,revision);require(bool(search['hits']),'Final ranked GC test must have nonempty real evidence hits')
        before=capture(rec,cfg['helper'],root,index,id+'-final-before-export')
        command,gc_folder=rec.command(id+'-final-gc-export',[cfg['helper'],'--root',str(root),'--index',str(index),'--gc']);require(command['exit']==0 and command['stdout_sha256']==before['sha256'],'Final GC changed complete persisted Export')
        require(candidate.query('search',root,index,request)==search,'Final GC changed nonempty seed query rank/order')
        # Recheck both historical seed windows with exact excerpt bytes, not just matching anchor text.
        history_exact=[]
        for c in project_cases:
            review=reviews[c['id']];require(review['status']=='PASS','Manual source review unresolved')
            for evidence in c['evidence']:
                if evidence['commit']==p['commit']:
                    matched=[r for r in primary['seeds'] if r['case']==c['id'] and r['path']==evidence['path'] and r.get('anchor')==evidence['anchor'] and r['status']=='PASS'];require(matched,'Current seed anchor lacks verified retrieval')
                else:
                    require(any(r['case']==c['id'] and r['path']==evidence['path'] for r in extra['history_seed_checks']),'Historical seed lacks verified retrieval')
            if c['history_window']:
                for witness in [r for r in extra['history_seed_checks'] if r['case']==c['id']]:
                    selector=witness['selector'];data=git(root,'cat-file','blob',selector['blob']);answer=candidate.query('inspect',root,index,{'historical':selector,'max_bytes':65536,'revision':revision});meta(answer,root,revision);span=answer['excerpt_range']
                    require(raw(answer['excerpt'])==data[span['start']['byte']:span['end']['byte']],'Historical excerpt differs from exact blob')
                    require(answer['location']['git_object']==selector['blob'],'Historical blob identity mismatch');history_exact.append({'case':c['id'],'path':witness['path'],'blob':selector['blob'],'content':answer['location']['content'],'range':span})
            seed_rows.append({'case':c['id'],'project':id,'status':'PASS','manual_source_review':str(QA/'preparation/seed-review.json'),'review_finding':review['finding'],'required_claims':c['required_claims'],'evidence_count':len(c['evidence']),'retrieval_report':done['primary'],'historical_retrieval_report':done['supplement'],'scope':'Source-grounded manual claim review plus exact retrieved evidence; corpus tests not rerun and no paid inference benchmark/gold promotion'})
        scans=[]
        for q in sorted(folder.glob('commands/*/command.json')):
            cmd=json.loads(q.read_text());argv=cmd['argv']
            if len(argv)>1 and argv[1]=='scan' and argv[argv.index('--root')+1]==str(root):scans.append({'command':str(q),'request':cmd['request'],'exit':cmd['exit'],'elapsed_seconds':cmd['elapsed_seconds'],'peak_rss_kib':cmd['max_rss_kib']})
        initial=scans[0];require(initial['exit']==0,'Initial scan failed')
        row={'project':id,'status':'PASS','root':str(root),'pin':p['commit'],'tree':p['tree'],'root_identity':status['root'],'revision':revision,'index':str(index),'index_bytes':sum(x.stat().st_size for x in index.parent.glob(index.name+'*')),'tracked_entries':len(inventories[id]),'coverage':status['coverage'],'diagnostics':status['diagnostics'],'initial_scan':initial,'all_scans':scans,'primary_report':done['primary'],'supplement_report':done['supplement'],'maintenance_report':done['maintenance'],'final_export':before,'final_gc_export':str(gc_folder/'stdout'),'nonempty_gc_query':request,'overview_components':extra['overview_components'],'conditional_entrypoints':[e for e in extra['entrypoints'] if e.get('condition')],'related_samples':extra['related_samples'],'cli_mcp_parity':extra['cli_mcp_parity'],'history_coverage':extra['history_coverage'],'exact_historical_inspections':history_exact}
        if id=='redoubt':row['required_extensions']={s:sum(path.endswith(s) for path in inventories[id]) for s in ('.ex','.exs','.erl')}
        if id=='vite':row['tracked_node_modules_paths']=[path for path in inventories[id] if 'node_modules' in pathlib.PurePosixPath(path).parts]
        if id=='prometheus':row['accepted_prefix_evidence']=json.loads((folder/id/'prefix-check.json').read_text())
        rows.append(row)
    preflight(plan,lock)
    report={'functional_qa':'PASS','m1_owner_decision':'pending orchestrator','product':cfg,'functional_binary_build_info':build_info,'functional_binary_cgo_enabled':int(cgo[1]) if cgo else None,'release_artifact_evidence':'Supplied independently by orchestrator; functional binary is not labeled cgo-free/static','report_driver_commit':git(QA,'rev-parse','HEAD').decode().strip(),'projects':rows,'seed_claim_reviews':seed_rows,'extra_gates':extras,'prior_binary_refresh_retest':str(QA/'integration/refresh-retest-72332858.json'),'original_failures_preserved':'runtime ingest-2eeaa0db-2, refresh-repro-2eeaa0db-aged and prometheus-yaml-repro-2eeaa0db','limits':['Linux amd64 execution only; no new ARM64/RISC-V hardware claim','Native Wash host/UI is M2; no-host Open verified','Language/relationship capability limits remain explicit in coverage and provenance','Paid inference A/B/C benchmarking and sealed gold promotion were not run','History is explicitly bounded64; six shallow public corpora report incomplete ancestors','Rollback/cancel gate uses exact supplied private-hook tests; no fabricated public fault operation']}
    save(a.output/'manifest.json',report);print(json.dumps({'functional_qa':'PASS','projects':len(rows),'seed_cases':len(seed_rows),'manifest':str(a.output/'manifest.json')}))
if __name__=='__main__':main()
