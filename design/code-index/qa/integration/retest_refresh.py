#!/usr/bin/env python3
"""Retest reviewed v5 refresh fix against backed-up original databases, without rebuilding."""
import argparse,json,pathlib,re,sqlite3,sys
from driver import Candidate,Recorder,QA,save,require,provenance,git

def capture(rec,helper,root,index,label):
    command,folder=rec.command(label,[str(helper),'--root',str(root),'--index',str(index)])
    require(command['exit']==0,'Full Export failed: '+str(folder))
    with (folder/'stdout').open('rb') as f:header=f.read(4096)
    match=re.search(rb'"revision":"([0-9a-f]+)"',header)
    require(match is not None,'Export revision header absent')
    return {'file':str(folder/'stdout'),'sha256':command['stdout_sha256'],'revision':match[1].decode()}

def main():
    ap=argparse.ArgumentParser();ap.add_argument('--runtime',type=pathlib.Path,required=True);ap.add_argument('--output',type=pathlib.Path,required=True);ap.add_argument('--module',type=pathlib.Path,required=True);args=ap.parse_args()
    require(not args.output.exists(),'Fresh retest output required');args.output.mkdir(parents=True);rec=Recorder(args.output,timeout=600)
    commit='7233285855a4e77245a242529ce37d33e7812e33'
    cfg=provenance(rec,args.module,commit);candidate=Candidate(rec,cfg['binary'],cfg['helper'])
    old=args.runtime/'ingest-2eeaa0db-2';lock={p['id']:p for p in json.loads((QA/'corpus.lock.json').read_text())['projects']};roots=json.loads((QA/'preparation/roots.json').read_text())
    results=[]
    requests=[(id,pathlib.Path(roots[id]),old/'indexes'/id/'index.sqlite',lock[id]['exclude_patterns']) for id in ('wash','redoubt','flask','ripgrep','vite')]
    requests.append(('aged-midnight',args.runtime/'refresh-repro-2eeaa0db/source',args.runtime/'refresh-repro-2eeaa0db-aged/index.sqlite',[]))
    for id,root,index,exclusions in requests:
        row={'project':id,'root':str(root),'original_index':str(index)}
        try:
            before=capture(rec,cfg['helper'],root,index,id+'-before-export')
            backup=args.output/'backups'/(id+'.sqlite');backup.parent.mkdir(parents=True,exist_ok=True)
            with sqlite3.connect(index.resolve().as_uri()+'?mode=ro',uri=True) as src,sqlite3.connect(backup) as dst:src.backup(dst)
            saved=capture(rec,cfg['helper'],root,backup,id+'-backup-export')
            require(saved['sha256']==before['sha256'],'SQLite backup differs from original full logical export')
            status=candidate.query('status',root,index,{})
            history=candidate.query('history',root,index,{'enrich':False,'limit':100})
            require(status['revision']==before['revision'],'Baseline status revision mismatch')
            phases=[]
            for verify in (False,True):
                scanned=candidate.query('scan',root,index,{'verify':verify,'exclusions':exclusions})
                require(scanned is not None,'Refresh command failed')
                after=capture(rec,cfg['helper'],root,index,id+('-verify' if verify else '-unchanged')+'-export')
                require(after['sha256']==before['sha256'] and scanned['revision']==before['revision'],'Full Export/revision/history changed unexpectedly in v5 refresh fix')
                phases.append({'verify':verify,'scan':scanned,'export':after})
            row.update(status='PASS',backup=str(backup),before=before,backup_export=saved,history_before=history,phases=phases)
        except Exception as e:row.update(status='FAIL',error=type(e).__name__+': '+str(e))
        results.append(row);save(args.output/'report.json',{'product':cfg,'results':results,'status':'FAIL' if any(x['status']=='FAIL' for x in results) else 'PASS'})
        print(id,row['status'],row.get('error',''),flush=True)
    return int(any(r['status']=='FAIL' for r in results))
if __name__=='__main__':sys.exit(main())
