#!/usr/bin/env python3
"""Continue verify/clean-export/GC independently after a failed unchanged refresh."""
import argparse,json,pathlib,sys
from driver import Candidate,Recorder,QA,sha,save,require,meta

def main():
    ap=argparse.ArgumentParser();ap.add_argument('--run',type=pathlib.Path,required=True);ap.add_argument('--output',type=pathlib.Path,required=True);ap.add_argument('--project');a=ap.parse_args()
    require(not a.output.exists(),'Fresh output required');a.output.mkdir(parents=True);rec=Recorder(a.output,1800)
    cfg=json.loads((a.run/'candidate.json').read_text())
    for key in ('binary','helper'):require(sha(pathlib.Path(cfg[key]).read_bytes())==cfg[key+'_sha256'],'Artifact digest mismatch')
    candidate=Candidate(rec,cfg['binary'],cfg['helper']);projects=json.loads((QA/'preparation/run-manifest.json').read_text())['projects'];lock={p['id']:p for p in json.loads((QA/'corpus.lock.json').read_text())['projects']};results=[]
    for p in projects:
        id=p['id']
        if a.project and a.project!=id:continue
        root=pathlib.Path(p['root']);index=a.run/'indexes'/id/'index.sqlite';row={'project':id,'root':str(root),'index':str(index)}
        try:
            before=candidate.export(root,index);require(before is not None,'No published source')
            scan=candidate.query('scan',root,index,{'verify':True,'exclusions':lock[id]['exclude_patterns']});revision=meta(scan,root)
            verified=candidate.export(root,index);require(verified==before,'Verify changed logical Export')
            clean=a.output/'clean-indexes'/id/'index.sqlite'
            require(candidate.query('scan',root,clean,{'verify':True,'exclusions':lock[id]['exclude_patterns']}) is not None,'Clean scan failed')
            refs=before.get('history',{}).get('coverage',{}).get('refs') or []
            if refs:
                require(len(refs)==1 and refs[0]['name']=='HEAD','Unexpected cached history scope')
                require(candidate.query('history',root,clean,{'enrich':True,'mode':'replace','ref':'HEAD','max_commits':64,'limit':100}) is not None,'Clean history failed')
            require(candidate.export(root,clean)==verified,'Clean versus incremental full Export differs')
            search=candidate.query('search',root,index,{'text':'value','limit':100,'revision':revision})
            require(candidate.export(root,index,True)==verified,'GC changes full Export')
            require(candidate.query('search',root,index,{'text':'value','limit':100,'revision':revision})==search,'GC changes ordered search')
            row.update(status='PASS',revision=revision,verified_scan=scan,clean_index=str(clean),index_bytes=sum(x.stat().st_size for x in index.parent.glob(index.name+'*')))
        except Exception as e:row.update(status='FAIL',error=type(e).__name__+': '+str(e))
        results.append(row);save(a.output/'report.json',results);print(id,row['status'],row.get('error',''),flush=True)
    return int(any(r['status']=='FAIL' for r in results))
if __name__=='__main__':sys.exit(main())
