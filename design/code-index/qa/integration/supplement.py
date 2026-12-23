#!/usr/bin/env python3
"""Execute paginated history, related, host-boundary and real CLI/MCP parity checks."""
import argparse,json,os,pathlib,re,selectors,subprocess,sys,time
from driver import Candidate,Recorder,QA,sha,save,require,meta,pathtext,raw,git,inspect_evidence

class MCP:
    def __init__(self,binary,root,index,folder,read_only=False):
        self.folder=folder;folder.mkdir(parents=True);self.events=[];self.seq=0
        self.err=(folder/'stderr').open('wb')
        self.argv=[str(binary),'serve','--mcp','--root',str(root),'--index',str(index),'--read-only='+str(read_only).lower()]
        self.p=subprocess.Popen(self.argv,stdin=subprocess.PIPE,stdout=subprocess.PIPE,stderr=self.err,text=True,bufsize=1)
        self.sel=selectors.DefaultSelector();self.sel.register(self.p.stdout,selectors.EVENT_READ)
        self.request('initialize',{'protocolVersion':'2025-03-26','capabilities':{},'clientInfo':{'name':'codeindex-functional-qa','version':'1'}})
        self.send({'jsonrpc':'2.0','method':'notifications/initialized'})
    def send(self,value):
        self.events.append({'sent':value});self.p.stdin.write(json.dumps(value)+'\n');self.p.stdin.flush();self.persist()
    def persist(self):save(self.folder/'transcript.json',{'argv':self.argv,'events':self.events})
    def request(self,method,params):
        self.seq+=1;seq=self.seq;self.send({'jsonrpc':'2.0','id':seq,'method':method,'params':params});deadline=time.monotonic()+120
        while time.monotonic()<deadline:
            if not self.sel.select(timeout=1):continue
            line=self.p.stdout.readline();require(bool(line),'MCP exited before response')
            value=json.loads(line);self.events.append({'received':value});self.persist()
            if value.get('id')==seq:require('error' not in value,'MCP protocol error '+str(value));return value['result']
        raise TimeoutError('MCP response timeout')
    def tool(self,op,request):
        value=self.request('tools/call',{'name':'source_'+op,'arguments':request})
        result=value.get('structuredContent')
        if result is None:result=json.loads(next(c['text'] for c in value['content'] if c['type']=='text'))
        return value.get('isError',False),result
    def close(self):
        self.p.stdin.close()
        try:self.p.wait(timeout=5)
        except subprocess.TimeoutExpired:self.p.kill();self.p.wait()
        self.err.close();self.sel.close();self.persist()

def pages(candidate,op,root,index,base,key):
    cursor=None;items=[];revision=None;seen=set()
    for _ in range(10000):
        request={**base,'limit':100 if op=='overview' else 10}
        if cursor:request['cursor']=cursor
        if revision:request['revision']=revision
        answer=candidate.query(op,root,index,request);revision=meta(answer,root,revision)
        repeated=candidate.query(op,root,index,request)
        require(repeated is not None,op+' repeated query failed; inspect recorded command error')
        require(answer==repeated,op+' repeated page differs')
        items.extend(answer.get(key) or [])
        cursor=answer.get('next_cursor');
        if not cursor:return items,revision
        require(cursor not in seen,'Repeated cursor');seen.add(cursor)
    raise ValueError('Page budget exhausted')

def expected_error(candidate,op,root,index,request,code):
    row,folder=candidate.rec.command('expected-'+code,[candidate.binary,op,'--root',str(root),'--index',str(index),'--request','-'],request)
    error=json.loads((folder/'stderr').read_bytes())
    require(row['exit']!=0 and error['error']['code']==code,'Expected '+code+' got '+str(error))
    candidate.rec.check('expected '+op+' '+code,True,{'command':str(folder),'error':error})
    return error

def project(candidate,project,root,index,folder,cases):
    rec=candidate.rec;status=candidate.query('status',root,index,{});revision=meta(status,root);require(status['indexed'],'No index')
    exported=candidate.export(root,index);require(exported['revision']==revision,'Export revision')
    files={pathtext(f['file']['path']):f for f in exported['files']};inventory={p:{'content':f['file']['content']} for p,f in files.items()}
    components,_=pages(candidate,'overview',root,index,{},'components')
    require(len({c['id'] for c in components})==len(components),'Duplicate paginated components')
    entries=candidate.query('overview',root,index,{'limit':100,'revision':revision}).get('entry_points') or []
    related=[]
    for f in exported['files']:
        for definition in (f['definitions'] or [])[:1]:
            if len(related)>=8:break
            answer=candidate.query('related',root,index,{'id':definition['id'],'direction':'both','depth':1,'limit':100,'include_candidates':True,'revision':revision});meta(answer,root,revision)
            for edge in answer['edges'] or []:
                require(edge['state'] in ('confirmed','candidate','unresolved','external'),'Bad edge state')
                require(edge.get('provenance',{}).get('method'),'Missing provenance')
            related.append({'definition':definition,'answer':answer})
        if len(related)>=8:break
    anchors=[]
    for case in cases:
        if case['project']!=project:continue
        for evidence in case['evidence']:
            if case['history_window'] and evidence['commit']!=git(root,'rev-parse','HEAD').decode().strip():continue
            terms=' '.join(dict.fromkeys(re.findall(r'[A-Za-z_][A-Za-z_0-9]*',evidence['anchor'])))
            if not terms:
                anchors.append({'case':case['id'],'path':evidence['path'],'status':'BLOCKED','reason':'No identifier terms'});continue
            hits,_=pages(candidate,'search',root,index,{'text':terms,'path_prefix':evidence['path']},'hits')
            witnesses=[];data=(root/evidence['path']).read_bytes();lines=data.splitlines(keepends=True)
            offset=sum(map(len,lines[:evidence['line_start']-1]))+lines[evidence['line_start']-1].find(evidence['anchor'].encode())
            for rank,hit in enumerate(hits,1):
                if pathtext(hit.get('location',{}).get('path',''))!=evidence['path']:continue
                inspected=inspect_evidence(candidate,root,index,hit['id'],revision,inventory);span=inspected['excerpt_range']
                if span['start']['byte']<=offset and span['end']['byte']>=offset+len(evidence['anchor'].encode()) and inspected['location']['content']==evidence['file_sha256']:
                    witnesses.append({'id':hit['id'],'rank':rank,'span':span});break
            anchors.append({'case':case['id'],'path':evidence['path'],'terms':terms,'status':'PASS' if witnesses else 'FAIL','witnesses':witnesses})
    representative=next(f['file'] for f in exported['files'] if f['file']['disposition']=='indexed')
    expected_error(candidate,'open',root,index,{'id':representative['id']},'host_unavailable')
    expected_error(candidate,'inspect',root,index,{'id':representative['id'],'revision':'stale-qa-revision'},'stale_revision')
    expected_error(candidate,'inspect',root,index,{'id':representative['id'],'root':str(root.parent/'wrong-root')},'invalid_argument')
    # Explicit bounded on-demand collection. 64 includes Redoubt's required after/before at positions 10/17.
    history=candidate.query('history',root,index,{'enrich':True,'mode':'replace','ref':'HEAD','max_commits':64,'limit':100});revision=meta(history,root)
    commits,_=pages(candidate,'history',root,index,{'enrich':False,'ref':'HEAD'},'commits')
    after=candidate.export(root,index);require(after['revision']==revision,'History export revision')
    coverage=history['history_coverage']
    shallow=git(root,'rev-parse','--is-shallow-repository').decode().strip()=='true'
    if shallow:require(coverage['shallow'] and not coverage['complete'],'Shallow history reported complete')
    require(len(commits)<=64,'History exceeded declared bound')
    history_checks=[]
    for case in cases:
        if case['project']!=project or not case['history_window']:continue
        window=case['history_window'];changes=[c for c in after['history']['changes'] if c['commit']==window['after']]
        require(sorted({pathtext(c['path']) for c in changes})==window['changed_paths'],'History window changed paths mismatch')
        commit=next(c for c in after['history']['commits'] if c['object_id']==window['after']);require(window['before'] in commit['parents'],'Expected history parent absent')
        for evidence in case['evidence']:
            change=next(c for c in changes if pathtext(c['path'])==evidence['path'])
            selector={'commit':change['commit'],'parent_ordinal':change['parent_ordinal'],'side':'after','blob':change['after_blob'],'path':change['path'],'start_byte':0}
            data=git(root,'cat-file','blob',change['after_blob']);lines=data.splitlines(keepends=True);selector['start_byte']=sum(map(len,lines[:evidence['line_start']-1]))
            result=candidate.query('inspect',root,index,{'historical':selector,'max_bytes':65536,'revision':revision});meta(result,root,revision)
            require(result['location']['content']==evidence['file_sha256'],'Historical source hash differs')
            require(evidence['anchor'].encode() in raw(result['excerpt']),'Historical anchor missing')
            history_checks.append({'case':case['id'],'path':evidence['path'],'selector':selector,'hash':result['location']['content']})
    require(after==candidate.export(root,index,True),'Post-history GC changed Export')
    mcp=MCP(candidate.binary,root,index,folder/'mcp')
    parity=[]
    try:
        listing=mcp.request('tools/list',{});require(len(listing['tools'])==8,'Missing MCP operations')
        requests=[('status',{}),('overview',{'limit':10}),('inspect',{'id':representative['id'],'max_bytes':4096}),('search',{'text':'value','limit':10}),('history',{'enrich':False,'ref':'HEAD','limit':10})]
        if related:requests.append(('related',{'id':related[0]['definition']['id'],'direction':'both','depth':1,'limit':10,'include_candidates':True}))
        for op,request in requests:
            cli=candidate.query(op,root,index,request);meta(cli,root)
            error,wire=mcp.tool(op,request);require(not error and cli==wire,'CLI/MCP mismatch '+op);parity.append(op)
        error,wire=mcp.tool('open',{'id':representative['id']});require(error and wire['error']['code']=='host_unavailable','MCP missing host behavior')
        error,wire=mcp.tool('status',{'root':str(root.parent/'wrong-root')});require(error and wire['error']['code']=='invalid_argument','MCP root scope')
    finally:mcp.close()
    final_status=candidate.query('status',root,index,{})
    result={'project':project,'root':str(root),'index':str(index),'root_identity':final_status['root'],'revision':final_status['revision'],'overview_components':len(components),'entrypoints':entries,'related_samples':related,'history_coverage':coverage,'history_seed_checks':history_checks,'cli_mcp_parity':parity,'index_bytes':sum(f.stat().st_size for f in index.parent.glob(index.name+'*')),'anchors':anchors,'status':'FAIL' if any(a['status']=='FAIL' for a in anchors) else 'PASS','limits':['Related samples check provenance/state, not exhaustive semantic resolution','No inference answers scored','Native host unavailable by design']}
    save(folder/'result.json',result);return result

def main():
    parser=argparse.ArgumentParser();parser.add_argument('--run',type=pathlib.Path,required=True);parser.add_argument('--output',type=pathlib.Path,required=True);parser.add_argument('--project');args=parser.parse_args()
    require(not args.output.exists(),'Supplement output must be fresh');args.output.mkdir(parents=True)
    config=json.loads((args.run/'candidate.json').read_text())
    for key in ('binary','helper'):require(sha(pathlib.Path(config[key]).read_bytes())==config[key+'_sha256'],'Artifact digest changed')
    rec=Recorder(args.output,timeout=300);candidate=Candidate(rec,config['binary'],config['helper'])
    cases=[json.loads(s) for s in (QA/'cases.seed.jsonl').read_text().splitlines()];plan=json.loads((QA/'preparation/run-manifest.json').read_text());results=[]
    for p in plan['projects']:
        if args.project and p['id']!=args.project:continue
        folder=args.output/p['id'];folder.mkdir()
        try:result=project(candidate,p['id'],pathlib.Path(p['root']),args.run/'indexes'/p['id']/'index.sqlite',folder,cases)
        except Exception as e:result={'project':p['id'],'status':'FAIL','error':type(e).__name__+': '+str(e)};save(folder/'result.json',result)
        results.append(result);save(args.output/'report.json',results);print(p['id'],result['status'],result.get('error',''),flush=True)
    return int(any(r['status']=='FAIL' for r in results))
if __name__=='__main__':sys.exit(main())
