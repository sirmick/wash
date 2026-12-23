#!/usr/bin/env python3
"""Existing scenario protocol adapter. Requires candidate.json in CODEINDEX_QA_CONFIG."""
import json, os, pathlib, sys
sys.path.insert(0,str(pathlib.Path(__file__).resolve().parent))
from driver import Candidate, Recorder, sha, require, save, meta, pathtext, raw, git

def run(request,config):
    for key in ('binary','helper'):
        require(sha(pathlib.Path(config[key]).read_bytes())==config[key+'_sha256'],'Candidate artifact changed: '+key)
    index_root=pathlib.Path(request['index_root']);index_root.mkdir(parents=True,exist_ok=True)
    checkpoint=request['checkpoint'];folder=index_root/'qa'/checkpoint['id']
    require(not folder.exists(),'Checkpoint already executed')
    folder.mkdir(parents=True);rec=Recorder(folder,timeout=90);candidate=Candidate(rec,config['binary'],config['helper']);gaps=[];root_ids=[]
    for name,path in request['live_roots'].items():
        root=pathlib.Path(path);expected=checkpoint['roots'][name];index=index_root/(name+'.sqlite')
        require(root.is_relative_to(index_root.parent) and not root.is_symlink(),'Scenario source outside generated scenario root')
        require(git(root,'rev-parse','HEAD').decode().strip()==expected['git']['head'],'Scenario HEAD changed')
        for f in expected['files']:require(sha((root/f['path']).read_bytes())==f['sha256'],'Scenario bytes changed')
        prior=index_root/(name+'-prior-export.json')
        if checkpoint['refresh_request']!='normal':
            require(prior.exists(),'No baseline export for failure setup')
            require(candidate.export(root,index)==json.loads(prior.read_text()),'Source changed published index without explicit refresh')
            gaps.append(checkpoint['refresh_request']+': private precommit hook inaccessible; no deterministic failure injected')
            continue
        scanned=candidate.query('scan',root,index,{'verify':True,'exclusions':checkpoint['exclude_patterns']});revision=meta(scanned,root);root_ids.append(scanned['root']['id'])
        history=candidate.query('history',root,index,{'enrich':True,'mode':'replace' if request['scenario']=='rewind_rewrite' else 'merge','ref':'HEAD','limit':100})
        revision=meta(history,root)
        exported=candidate.export(root,index);require(exported['revision']==revision,'Wrong exported revision')
        source={pathtext(f['file']['path']):f for f in exported['files'] if f['file']['kind']!='directory' and pathtext(f['file']['path'])!='.git' and not pathtext(f['file']['path']).startswith('.git/')}
        require(set(source)=={f['path'] for f in expected['files']},'Synthetic source set mismatch')
        for f in expected['files']:
            fact=source[f['path']];record=fact['file']
            if not f['eligible']:require(record['disposition']=='skipped','Excluded source still eligible')
            else:
                require(record['content']==f['sha256'] and record['disposition'] in ('indexed','text_only','unsupported'),'Synthetic content mismatch')
                syntax=f.get('syntax',{})
                if 'definitions' in syntax and isinstance(syntax['definitions'],list):
                    require({d['name'] for d in fact['definitions'] or []}=={d['name'] for d in syntax['definitions']},'Synthetic definition names differ')
                if 'parse_error' in syntax:require(any(d['code']=='parse_error' for d in fact['diagnostics'] or []),'Missing parse-error disposition')
        commits=exported['history']['commits'] or [];changes=exported['history']['changes'] or []
        require({c['object_id'] for c in commits}=={c['commit'] for c in expected['git']['history']},'History reachability mismatch')
        for c in expected['git']['history']:
            actual=next(x for x in commits if x['object_id']==c['commit']);require((actual['parents'] or [])==c['parents'],'Git parent order mismatch')
            for delta in c['parent_changes']:
                ordinal=-1 if delta['parent'] is None else delta['parent_ordinal']
                got=sorted(('A' if ch['kind']=='add' else 'D' if ch['kind']=='delete' else 'M')+'\t'+pathtext(ch['path']) for ch in changes if ch['commit']==c['commit'] and ch['parent_ordinal']==ordinal)
                require(got==sorted(delta['name_status']),'Parent-relative history changes differ')
        # Historical Inspect verifies actual before/after blobs, including deleted paths.
        for change in changes:
            if pathtext(change['path'])!='alpha.py':continue
            for side in ('before','after'):
                blob=change.get(side+'_blob')
                if not blob:continue
                result=candidate.query('inspect',root,index,{'revision':revision,'historical':{'commit':change['commit'],'parent_ordinal':change['parent_ordinal'],'side':side,'blob':blob,'path':change['path'],'start_byte':0},'max_bytes':65536})
                meta(result,root,revision);data=git(root,'cat-file','blob',blob)
                require(result['location']['content']==sha(data) and raw(result['excerpt'])==data,'Historical Inspect substituted wrong bytes')
        search=candidate.query('search',root,index,{'text':'value','revision':revision,'limit':100});meta(search,root,revision)
        require(search==candidate.query('search',root,index,{'text':'value','revision':revision,'limit':100}),'Nondeterministic synthetic search')
        clean=folder/(name+'-clean.sqlite')
        candidate.query('scan',root,clean,{'verify':True,'exclusions':checkpoint['exclude_patterns']})
        candidate.query('history',root,clean,{'enrich':True,'mode':'replace','ref':'HEAD','limit':100})
        require(exported==candidate.export(root,clean),'Clean versus incremental Export differs')
        require(exported==candidate.export(root,index,True),'GC changed full persisted Export')
        require(search==candidate.query('search',root,index,{'text':'value','revision':revision,'limit':100}),'GC changed ranking')
        save(prior,exported);rec.check(name+' source/history/clean-incremental/GC',True,{'root':scanned['root'],'revision':revision,'index':str(index)})
    require(len(set(root_ids))==len(root_ids),'Independent checkouts share root identity')
    gaps+=['Syntactic definition checks do not certify dynamic resolution','Failure/cancel injection unavailable; broader lifecycle and MCP checks remain separate']
    result={'status':'BLOCKED','evidence':[str(folder/'checks.json')],'gaps':gaps}
    save(folder/'result.json',result);return result

if __name__=='__main__':
    request=None
    try:
        request=json.load(sys.stdin);config=json.loads(pathlib.Path(os.environ['CODEINDEX_QA_CONFIG']).read_text());result=run(request,config)
    except Exception as exc:
        result={'status':'FAIL','evidence':[],'gaps':[type(exc).__name__+': '+str(exc)]}
        if request:
            target=pathlib.Path(request['index_root'])/'qa'/request['checkpoint']['id']/'adapter-failure.json';save(target,result);result['evidence']=[str(target)]
    print(json.dumps(result))
