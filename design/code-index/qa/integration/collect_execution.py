#!/usr/bin/env python3
"""Collect immutable execution pointers and current root/index revisions; never infer acceptance."""
import argparse,json,pathlib,sys
from driver import Candidate,Recorder,QA,sha,save,require,git,pinned_inventory

def main():
    ap=argparse.ArgumentParser();ap.add_argument('--runtime',type=pathlib.Path,required=True);ap.add_argument('--output',type=pathlib.Path,required=True);a=ap.parse_args()
    require(not a.output.exists(),'Fresh collection output required');a.output.mkdir(parents=True);rec=Recorder(a.output)
    run=a.runtime/'ingest-2eeaa0db-2';cfg=json.loads((run/'candidate.json').read_text());c=Candidate(rec,cfg['binary'],cfg['helper'])
    for key in ('binary','helper'):require(sha(pathlib.Path(cfg[key]).read_bytes())==cfg[key+'_sha256'],'Artifact changed')
    lock=json.loads((QA/'corpus.lock.json').read_text());plan={p['id']:p for p in json.loads((QA/'preparation/run-manifest.json').read_text())['projects']};checks=json.loads((run/'checks.json').read_text());rows=[]
    commands=[(p,json.loads(p.read_text())) for p in sorted((run/'commands').glob('*/command.json'))]
    for p in lock['projects']:
        id=p['id'];root=pathlib.Path(plan[id]['root']);index=run/'indexes'/id/'index.sqlite';status=c.query('status',root,index,{})
        inv=pinned_inventory(root,p['commit'],p['tree'])
        scans=[]
        for path,command in commands:
            argv=command['argv']
            if len(argv)>1 and argv[1]=='scan' and '--root' in argv and argv[argv.index('--root')+1]==str(root):
                result=json.loads((path.parent/'stdout').read_bytes()) if command['exit']==0 else None
                scans.append({'command':str(path),'exit':command['exit'],'seconds':command['elapsed_seconds'],'peak_rss_kib':command['max_rss_kib'],'request':command['request'],'result':result,'stderr':(path.parent/'stderr').read_text()})
        completed=list(a.runtime.glob('supplement-2eeaa0db-'+id+'-*/report.json'));supplementary=max(completed,key=lambda p:p.stat().st_mtime_ns) if completed else a.runtime/('supplement-2eeaa0db-'+id+'-1')/'report.json';maintenance=a.runtime/('maintenance-2eeaa0db-'+id+'-1')/'report.json'
        sup=json.loads(supplementary.read_text())[0] if supplementary.exists() else None
        maint=json.loads(maintenance.read_text())[0] if maintenance.exists() else None
        row={'project':id,'root':str(root),'pin':p['commit'],'tree':p['tree'],'source_inventory_count':len(inv),'source_unchanged':True,'source_shallow':git(root,'rev-parse','--is-shallow-repository').decode().strip()=='true','index':str(index),'status_result':status,'published':bool(status and status.get('indexed')),'revision':status.get('revision') if status else None,'index_bytes':sum(f.stat().st_size for f in index.parent.glob(index.name+'*')),'scans':scans,'coverage_reconciled':any(x['name']==id+' coverage' and x['status']=='PASS' for x in checks),'supplement_attempts':[{'report':str(p),'status':json.loads(p.read_text())[0]['status']} for p in completed],'supplement_report':str(supplementary) if sup else None,'supplement_status':sup['status'] if sup else 'BLOCKED','maintenance_report':str(maintenance) if maint else None,'maintenance_status':maint['status'] if maint else 'BLOCKED','seed_retrieval':sup.get('anchors',[]) if sup else [],'history_seed_retrieval':sup.get('history_seed_checks',[]) if sup else [],'conditional_entrypoints': [e for e in sup.get('entrypoints',[]) if e.get('condition')] if sup else [],'overview_components':sup.get('overview_components') if sup else None,'cli_mcp_parity':sup.get('cli_mcp_parity') if sup else [],'history_coverage':sup.get('history_coverage') if sup else None}
        if id=='redoubt':row['required_extensions']={ext:sum(path.endswith(ext) for path in inv) for ext in ('.ex','.exs','.erl')}
        if id=='vite':row['tracked_node_modules']=sum('node_modules' in pathlib.PurePosixPath(path).parts for path in inv)
        rows.append(row)
    report={'overall':'FAIL','product':cfg,'collection_driver':git(QA,'rev-parse','HEAD').decode().strip(),'projects':rows,'blockers':['ingest-refresh-sizehash','ingest-prometheus-yaml-prefix'],'scope':'Real execution of exact product; semantic inference unrun; M1 decision belongs to orchestrator','synthetic_run':str(a.runtime/'scenarios-execution-2eeaa0db-2'),'synthetic_boundary_audit':str(a.runtime/'synthetic-boundary-audit-2eeaa0db'),'engine_tests':str(a.runtime/'engine-tests-2eeaa0db'),'original_failed_build':str(a.runtime/'ingest-2eeaa0db-1')}
    save(a.output/'manifest.json',report)
    print(json.dumps({'published':sum(p['published'] for p in rows),'projects':[(p['project'],p['published'],p['supplement_status'],p['maintenance_status']) for p in rows],'manifest':str(a.output/'manifest.json')}))
if __name__=='__main__':main()
