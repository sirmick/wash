#!/usr/bin/env python3
"""Recorded corpus QA. Only explicit run subcommand invokes an assigned candidate."""
import argparse, base64, collections, hashlib, json, os, pathlib, platform, re, shutil, signal, subprocess, sys, time
HERE=pathlib.Path(__file__).resolve().parent
QA=HERE.parent
DISPOSITIONS={'indexed','text_only','unsupported','binary','skipped','error'}
SEARCHABLE={'indexed','text_only','unsupported'}
def sha(data): return hashlib.sha256(data).hexdigest()
def save(path,obj):
    path.parent.mkdir(parents=True,exist_ok=True)
    path.write_text(json.dumps(obj,indent=2,sort_keys=True)+'\n')
def raw(value):
    if isinstance(value,str): return value.encode()
    if isinstance(value,dict) and set(value)=={'base64'}: return base64.b64decode(value['base64'],validate=True)
    raise ValueError('Invalid wire text/path')
def pathtext(value): return raw(value).decode('utf-8','surrogateescape')
def git(root,*args): return subprocess.check_output(['git','-C',str(root),*args],stderr=subprocess.PIPE)
def require(condition,message):
    if not condition: raise ValueError(message)
def clean_output(root):
    root=root.resolve()
    allowed=[pathlib.Path('/tmp')]+[pathlib.Path(os.environ[k]).resolve() for k in ('WASH_RUNTIME_DIR','WASH_FIXTURES') if os.environ.get(k)]
    require(any(root!=a and root.is_relative_to(a) for a in allowed),'Run root must be new scratch child of /tmp or WASH runtime/fixtures')
    require(not root.exists(),'Refuse existing run root')
    root.mkdir(parents=True)
    return root

class Recorder:
    def __init__(self,root,timeout=1800): self.root=root; self.timeout=timeout; self.number=0; self.checks=[]
    def check(self,name,ok,detail=None,blocked=False):
        row={'name':name,'status':'BLOCKED' if blocked else 'PASS' if ok else 'FAIL','detail':detail}
        self.checks.append(row); save(self.root/'checks.json',self.checks); return ok
    def command(self,label,argv,request=None,cwd=None):
        self.number+=1; folder=self.root/'commands'/('%04d-'%self.number+re.sub('[^a-zA-Z0-9_-]','_',label));folder.mkdir(parents=True)
        row={'argv':[str(a) for a in argv],'cwd':str(cwd) if cwd else None,'request':request,'status':'RUNNING','environment':{k:os.environ.get(k) for k in ('GOMODCACHE','GOCACHE')}}
        save(folder/'command.json',row)
        metrics=folder/'resources.txt'; timed=pathlib.Path('/usr/bin/time').is_file()
        cmd=(['/usr/bin/time','-v','-o',str(metrics),'--'] if timed else [])+row['argv']
        start=time.monotonic(); proc=None
        with (folder/'stdout').open('wb') as out,(folder/'stderr').open('wb') as err:
            try:
                proc=subprocess.Popen(cmd,cwd=cwd,stdin=subprocess.PIPE,stdout=out,stderr=err,start_new_session=True,env={**os.environ,'GOWORK':'off'} if str(argv[0])=='go' else None)
                proc.communicate(None if request is None else json.dumps(request).encode(),timeout=self.timeout)
                row['exit']=proc.returncode
            except subprocess.TimeoutExpired:
                os.killpg(proc.pid,signal.SIGKILL);proc.wait();row.update(exit=124,error='timeout')
            except OSError as exc: row.update(exit=127,error=str(exc))
        row['elapsed_seconds']=time.monotonic()-start
        text=metrics.read_text() if metrics.exists() else ''
        match=re.search(r'Maximum resident set size \(kbytes\): (\d+)',text)
        row['max_rss_kib']=int(match[1]) if match else None
        row['status']='PASS' if row['exit']==0 else 'FAIL'
        row['stdout_sha256']=sha((folder/'stdout').read_bytes());row['stderr_sha256']=sha((folder/'stderr').read_bytes())
        save(folder/'command.json',row)
        return row,folder
    def json_command(self,label,argv,request=None,cwd=None):
        row,folder=self.command(label,argv,request,cwd)
        if row['exit']!=0: self.check(label,False,{'command':str(folder),'exit':row['exit']});return None
        try: value=json.loads((folder/'stdout').read_bytes())
        except (ValueError,UnicodeError) as exc: self.check(label,False,{'command':str(folder),'invalid_json':str(exc)});return None
        return value

def pinned_inventory(root,commit,tree):
    require(root.is_dir() and not root.is_symlink(),'Missing or symlink source root')
    require(git(root,'rev-parse','HEAD').decode().strip()==commit,'Wrong HEAD: '+str(root))
    require(git(root,'rev-parse','HEAD^{tree}').decode().strip()==tree,'Wrong tree')
    require(not git(root,'diff','--cached','--name-only','--no-ext-diff','HEAD'),'Staged source differs from pinned HEAD')
    result={}
    for entry in git(root,'ls-tree','-rz',commit).split(b'\0'):
        if not entry: continue
        meta,name=entry.split(b'\t',1);mode,kind,oid=meta.decode().split();name=os.fsdecode(name)
        require(kind=='blob','Gitlink boundary requires explicit policy: '+name)
        p=root/name
        if mode=='120000': require(p.is_symlink(),'Expected symlink');data=os.fsencode(os.readlink(p))
        else:
            require(p.is_file() and not p.is_symlink(),'Wrong file type: '+name);data=p.read_bytes()
            require(bool(p.stat().st_mode & 0o111)==(mode=='100755'),'Executable mode differs: '+name)
        header=b'blob '+str(len(data)).encode()+b'\0'
        blob=(hashlib.sha1 if len(oid)==40 else hashlib.sha256)(header+data).hexdigest()
        checkout_transform=None
        if blob!=oid and mode!='120000':
            # Git's declared CRLF checkout is not a source edit. Never run clean filters.
            attributes=git(root,'check-attr','--cached','-z','text','eol','--',name).split(b'\0')
            attrs={attributes[i+1]:attributes[i+2] for i in range(0,len(attributes)-1,3)}
            normalized=data.replace(b'\r\n',b'\n')
            normalized_oid=(hashlib.sha1 if len(oid)==40 else hashlib.sha256)(b'blob '+str(len(normalized)).encode()+b'\0'+normalized).hexdigest()
            if attrs.get(b'text') in (b'set',b'unspecified',b'auto') and attrs.get(b'eol')==b'crlf' and normalized_oid==oid:
                checkout_transform='declared_crlf';blob=normalized_oid
        require(blob==oid,'Working bytes differ despite Git status: '+name)
        result[name]={'content':sha(data),'size':len(data),'kind':'symlink' if mode=='120000' else 'regular','mode':mode,'git_blob':oid,'checkout_transform':checkout_transform}
    actual=set()
    for parent,dirs,files in os.walk(root,followlinks=False):
        if pathlib.Path(parent)==root: dirs[:]=[d for d in dirs if d!='.git'];files=[f for f in files if f!='.git']
        for d in list(dirs):
            if (pathlib.Path(parent)/d).is_symlink(): files.append(d);dirs.remove(d)
        actual.update((pathlib.Path(parent)/f).relative_to(root).as_posix() for f in files)
    require(actual==set(result),'Unexpected/missing filesystem paths (including ignored installs): '+str(sorted(actual^set(result))[:20]))
    return result

def excluded(path,patterns):
    # Locked corpus policy only; fail rather than silently widening future glob policy.
    require(all(p in ['.git/**','.wash/**','.claude/**','target/**','node_modules/**','out/**'] for p in patterns),'Unsupported corpus exclusion recipe')
    return any(path.startswith(p[:-2]) for p in patterns)

def reconcile(export,inventory,patterns,coverage):
    facts=export['files']; bypath={pathtext(f['file']['path']):f for f in facts}
    require(len(bypath)==len(facts),'Duplicate file path in Export')
    manifests={pathtext(f['path']):f for f in export['manifest']['files']}
    require(len(manifests)==len(export['manifest']['files']),'Duplicate manifest path')
    # .git internals are operational metadata; tracked .wash etc still must be accounted.
    source={p:f for p,f in bypath.items() if not p.startswith('.git/') and p!='.git' and f['file']['kind']!='directory'}
    require(set(source)==set(inventory),'Inventory mismatch: missing='+str(sorted(set(inventory)-set(source))[:30])+' extra='+str(sorted(set(source)-set(inventory))[:30]))
    counts=collections.defaultdict(collections.Counter); rows=[]
    for p,f in source.items():
        rec=f['file']; disp=rec['disposition']; language=rec['language']; original=inventory[p]
        require(disp in DISPOSITIONS,'Unknown disposition')
        require(p in manifests,'Fact missing from manifest')
        require(all(manifests[p][k]==rec[k] for k in ('content','language','disposition','kind')),'Manifest/fact disagreement')
        if excluded(p,patterns): require(disp=='skipped' and rec.get('exclusion_reason'),'Missing explicit exclusion disposition: '+p)
        elif original['kind']=='symlink': require(disp=='skipped','Symlink must not be followed')
        else:
            require(disp!='skipped','Eligible file silently skipped: '+p)
            if disp in SEARCHABLE: require(rec['content']==original['content'],'Content hash mismatch: '+p)
        require(disp!='error','Published error disposition')
        if disp!='indexed':require(bool(rec.get('reason')),'Missing non-indexed disposition reason: '+p)
        parse_error=any(d['code']=='parse_error' for d in f.get('diagnostics',[]) or [])
        require(not parse_error or disp=='indexed','Parse error is not indexed disposition')
        counts[language][disp]+=1;counts[language]['parse_errors']+=int(parse_error)
        rows.append({'path':p,'language':language,'extension':pathlib.Path(p).suffix,'disposition':disp,'parse_error':parse_error,'reason':rec.get('reason'),'capabilities':f['capabilities']})
    # Coverage includes all discovered non-directory operational records, too.
    all_counts=collections.defaultdict(collections.Counter)
    for f in facts:
        r=f['file']
        if r['kind']=='directory':continue
        c=all_counts[r['language']];c[r['disposition']]+=1;c['files']+=1
        if r['kind']=='regular' and r['size']>=0:c['bytes']+=r['size']
        c['parse_errors']+=int(any(d['code']=='parse_error' for d in f.get('diagnostics',[]) or []))
    require({c['language'] for c in coverage}==set(all_counts),'Coverage language set mismatch')
    for c in coverage:
        expected=all_counts[c['language']]
        for key in ('indexed','text_only','unsupported','binary','skipped','files','bytes','parse_errors'):
            require(c[key]==expected[key],'Coverage mismatch '+key)
        require(c['errors']==expected['error']==0 and c['parsed']==c['indexed'],'Coverage errors/parsed mismatch')
    return {'tracked_files':len(source),'per_language':dict(counts),'files':rows,'operational_extra_count':len(bypath)-len(source)}

class Candidate:
    def __init__(self,rec,binary,helper):self.rec=rec;self.binary=str(binary);self.helper=str(helper)
    def query(self,op,root,index,request):
        return self.rec.json_command(op,[self.binary,op,'--root',str(root),'--index',str(index),'--request','-'],request)
    def export(self,root,index,gc=False):
        return self.rec.json_command('gc-export' if gc else 'export',[self.helper,'--root',str(root),'--index',str(index)]+(['--gc'] if gc else []))

def meta(result,root,revision=None):
    require(isinstance(result,dict),'Missing JSON result')
    require(result['root']['absolute_path']==str(root) and result['root']['id'] and result['revision'],'Wrong/missing root or revision')
    if revision:require(result['revision']==revision,'Mixed revisions')
    return result['revision']

def inspect_evidence(candidate,root,index,node,revision,inventory):
    result=candidate.query('inspect',root,index,{'id':node,'revision':revision,'max_bytes':65536})
    meta(result,root,revision)
    location=result.get('location')
    if location:
        p=pathtext(location['path']);require(p in inventory,'Inspect path outside inventory')
        require(location['content']==inventory[p]['content'],'Inspect wrong source hash')
        span=result.get('excerpt_range');require(span is not None,'Missing excerpt byte range')
        data=(root/p).read_bytes();start=span['start']['byte'];end=span['end']['byte']
        require(0<=start<=end<=len(data),'Invalid excerpt byte bounds')
        require(raw(result['excerpt'])==data[start:end],'Inspect excerpt differs from source bytes')
    return result

def corpus_project(candidate,p,root,index,inventory,cases):
    rec=candidate.rec;pat=p['exclude_patterns'];report={'project':p['id'],'root':str(root),'index':str(index),'checks':[]}
    scan=candidate.query('scan',root,index,{'verify':False,'exclusions':pat});revision=meta(scan,root)
    status=candidate.query('status',root,index,{});meta(status,root,revision);require(status['indexed'],'Status unindexed after scan')
    export=candidate.export(root,index);require(export and export['revision']==revision,'Export revision mismatch')
    report.update(revision=revision,root_identity=scan['root'],scan=scan,coverage=reconcile(export,inventory,pat,scan['coverage']))
    rec.check(p['id']+' coverage',True,{'eligible_set_reconciled':True})
    overview=candidate.query('overview',root,index,{'revision':revision,'limit':5});meta(overview,root,revision)
    inspected=[]
    for component in overview.get('components',[]) or []:
        node=inspect_evidence(candidate,root,index,component['id'],revision,inventory)
        require(node.get('component',{}).get('id')==component['id'],'Component inspection mismatch')
        for evidence in (component.get('evidence',[]) or component.get('files',[]) or [])[:2]:
            inspected.append(inspect_evidence(candidate,root,index,evidence,revision,inventory))
    for entry in (overview.get('entry_points') or [])[:10]:
        inspected.append(inspect_evidence(candidate,root,index,entry['definition'],revision,inventory))
    rec.check(p['id']+' overview-to-source',bool(inspected),{'source_inspections':len(inspected),'truncated':overview.get('truncated')})
    seeds=[]
    for c in cases:
        if c['project']!=p['id']:continue
        for e in c['evidence']:
            if e['commit']!=p['commit']:
                seeds.append({'case':c['id'],'path':e['path'],'status':'BLOCKED','reason':'Historical anchor requires explicit history collection; handled in synthetic adapter, not current-source retrieval'})
                continue
            # Search identifier terms; verify the original exact anchor span independently.
            terms=' '.join(dict.fromkeys(re.findall(r'[A-Za-z_][A-Za-z_0-9]*',e['anchor'])))
            require(bool(terms),'Seed anchor lacks searchable identifier terms')
            request={'revision':revision,'text':terms,'path_prefix':e['path'],'limit':100}
            answer=candidate.query('search',root,index,request);meta(answer,root,revision)
            again=candidate.query('search',root,index,request)
            require(answer==again,'Nondeterministic ordered search')
            hits=[]
            for rank,hit in enumerate(answer.get('hits',[]) or [],1):
                loc=hit.get('location')
                if not loc or pathtext(loc['path'])!=e['path']:continue
                witness=inspect_evidence(candidate,root,index,hit['id'],revision,inventory)
                if witness.get('location',{}).get('content')!=e['file_sha256']:continue
                text=raw(witness['excerpt']).decode(errors='replace')
                source=(root/e['path']).read_bytes();lines=source.splitlines(keepends=True)
                offset=sum(len(line) for line in lines[:e['line_start']-1])+lines[e['line_start']-1].find(e['anchor'].encode())
                window=witness['excerpt_range']
                if e['anchor'] in text and window['start']['byte']<=offset and window['end']['byte']>=offset+len(e['anchor'].encode()):
                    hits.append({'rank':rank,'id':hit['id'],'excerpt_range':witness['excerpt_range'],'truncated':witness['truncated']})
            row={'case':c['id'],'path':e['path'],'anchor':e['anchor'],'status':'PASS' if hits else 'FAIL','witnesses':hits,'search_terms':terms,'semantic_answer':'Separate source-grounded manual review; no inference benchmark score'}
            seeds.append(row);rec.check(p['id']+' '+c['id']+' anchor',bool(hits),row)
    report['seeds']=seeds
    for phase,verify in [('unchanged',False),('verify',True)]:
        refreshed=candidate.query('scan',root,index,{'verify':verify,'exclusions':pat});meta(refreshed,root,revision)
        fresh=candidate.export(root,index);require(fresh==export,phase+' changed logical Export')
        report[phase]=refreshed
        require(refreshed['reused']>0 or not any(f['file']['disposition'] in SEARCHABLE for f in export['files']),phase+' no reuse evidence')
        rec.check(p['id']+' '+phase,True,{'read':refreshed['read'],'reused':refreshed['reused']})
    aftergc=candidate.export(root,index,True);require(aftergc==export,'GC changed persisted logical Export')
    repeat=candidate.query('overview',root,index,{'revision':revision,'limit':5});require(overview==repeat,'GC changed overview')
    rec.check(p['id']+' GC/export/query invariance',True,{'revision':revision})
    report['disk_bytes']=sum(f.stat().st_size for f in index.parent.glob(index.name+'*') if f.is_file())
    report['status']='FAIL' if any(r['status']=='FAIL' for r in seeds) or not inspected else 'PASS'
    report['limits']=['No semantic gold scoring','No CLI/MCP parity or host navigation','Overview first page only; truncation retained','Real rollback needs deterministic injection','Corpus historical anchors not yet queried']
    return report

def provenance(rec,module,commit,binary=None,binary_sha=None):
    require(re.fullmatch('[0-9a-f]{40}',commit or '') is not None,'Expected full source commit SHA required')
    require(git(module,'rev-parse','HEAD').decode().strip()==commit,'Module checkout HEAD does not match expected commit')
    require(not git(module,'status','--porcelain','--untracked-files=all'),'Module checkout must be clean')
    relative=git(module,'rev-parse','--show-prefix').decode().strip().rstrip('/')
    require(relative and (module/'go.mod').is_file(),'Module must be a subdirectory with go.mod')
    # Copy only the named committed module, not possibly ignored working artifacts.
    repository=git(module,'rev-parse','--show-toplevel').decode().strip()
    row,folder=rec.command('module-archive',['git','-C',repository,'archive',commit+':'+relative])
    require(row['exit']==0,'Cannot archive module')
    work=rec.root/'build-module';work.mkdir()
    row,_=rec.command('unpack-module',['tar','-xf',str(folder/'stdout'),'-C',str(work)])
    require(row['exit']==0 and (work/'go.mod').is_file(),'Cannot unpack module/go.mod')
    rec.command('go-version',['go','version'])
    rec.command('host',['uname','-a'])
    helper=rec.root/'oracle';helper_source=rec.root/'oracle.go';shutil.copyfile(HERE/'oracle.go',helper_source)
    row,_=rec.command('build-oracle',['go','build','-buildvcs=false','-o',str(helper),str(helper_source)],cwd=work)
    require(row['exit']==0,'Maintenance helper build failed')
    if binary:
        binary=pathlib.Path(binary).resolve()
        require(re.fullmatch('[0-9a-f]{64}',binary_sha or '') is not None,'Expected binary SHA-256 required')
        require(binary.is_file() and sha(binary.read_bytes())==binary_sha,'Binary SHA-256 mismatch')
        row,folder=rec.command('binary-buildinfo',['go','version','-m',str(binary)])
        info=(folder/'stdout').read_text(errors='replace')
        match=re.search(r'vcs.revision=([0-9a-f]+)',info)
        require(row['exit']==0 and match is not None and match[1]==commit,'External binary commit provenance missing/mismatch; build from pinned module instead')
        require('vcs.modified=true' not in info,'External binary built from modified source')
    else:
        binary=rec.root/'codeindex'
        row,_=rec.command('build-cli',['go','build','-buildvcs=false','-o',str(binary),'./cmd/codeindex'],cwd=work)
        require(row['exit']==0,'CLI build failed')
        binary_sha=sha(binary.read_bytes())
    rec.command('built-binary-info',['go','version','-m',str(binary)])
    result={'source_tree':git(module,'rev-parse',commit+'^{tree}').decode().strip(),'driver_commit':git(HERE,'rev-parse','HEAD').decode().strip(),'binary_size':binary.stat().st_size,'source_commit':commit,'module':str(module),'module_tree':git(module,'rev-parse',commit+':'+relative).decode().strip(),'binary':str(binary),'binary_sha256':binary_sha,'helper':str(helper),'helper_sha256':sha(helper.read_bytes()),'helper_source_sha256':sha(helper_source.read_bytes()),'api_reference_commit':'09b9986ce612df3568f0804d983c5e17227e64bf','platform':platform.platform()}
    save(rec.root/'candidate.json',result);return result

def preflight(plan,lock):
    require(len(plan['projects'])==8 and {p['id'] for p in plan['projects']}=={p['id'] for p in lock['projects']},'All eight projects required')
    require(plan['lock_sha256']==sha((QA/'corpus.lock.json').read_bytes()),'Preparation lock digest mismatch')
    inventories={};roots={}
    for p in lock['projects']:
        prepared=next(x for x in plan['projects'] if x['id']==p['id'])
        root=pathlib.Path(prepared['root'])
        require(root.is_absolute() and prepared['commit']==p['commit'] and prepared['tree']==p['tree'],'Plan pin mismatch')
        require(root.resolve()!=pathlib.Path('/home/mcloonan/wash') and not root.resolve().is_relative_to('/home/mcloonan/redoubt'),'Owner root forbidden')
        inventories[p['id']]=pinned_inventory(root,p['commit'],p['tree']);roots[p['id']]=root
        require(len(inventories[p['id']])==p['tracked_entries'],'Tracked count differs from lock')
    require(len({r.resolve() for r in roots.values()})==8,'Duplicate corpus root')
    return inventories,roots

def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('action',choices=['run','scenarios'])
    parser.add_argument('--run-root',type=pathlib.Path,required=True)
    parser.add_argument('--module',type=pathlib.Path,required=True)
    parser.add_argument('--expected-commit',required=True)
    parser.add_argument('--binary',type=pathlib.Path)
    parser.add_argument('--binary-sha256')
    parser.add_argument('--manifest',type=pathlib.Path,default=QA/'preparation/run-manifest.json')
    parser.add_argument('--timeout',type=int,default=1800)
    args=parser.parse_args()
    output=clean_output(args.run_root);rec=Recorder(output,args.timeout)
    report={'status':'BLOCKED','assignment_execution':'explicit candidate run','projects':[],'gaps':[]}
    try:
        require(args.timeout>0,'Timeout must be positive')
        # Validate binary arguments before any build/index action.
        require(bool(args.binary)==bool(args.binary_sha256),'Binary path and SHA must be paired')
        if args.binary:require(args.binary.is_file() and sha(args.binary.read_bytes())==args.binary_sha256,'Binary SHA-256 mismatch')
        require(args.expected_commit!='09b9986ce612df3568f0804d983c5e17227e64bf','Known-defective API reference is not an acceptance candidate')
        lock=json.loads((QA/'corpus.lock.json').read_text());plan=json.loads(args.manifest.read_text())
        inventories,roots=preflight(plan,lock)
        save(output/'preflight.json',{'roots':{k:str(v) for k,v in roots.items()},'source_counts':{k:len(v) for k,v in inventories.items()},'git_status_observations':{k:git(v,'status','--porcelain','--untracked-files=all').decode(errors='replace') for k,v in roots.items()},'lock_sha256':sha((QA/'corpus.lock.json').read_bytes())})
        for id,inventory in inventories.items():save(output/'source-inventory'/(id+'.json'),inventory)
        roots_file=output/'roots.json';save(roots_file,{k:str(v) for k,v in roots.items()})
        validation,_=rec.command('seed-integrity',[sys.executable,str(QA/'validate_pack.py'),'--roots',str(roots_file)])
        require(validation['exit']==0,'Seed integrity check failed')
        candidate_info=provenance(rec,args.module.resolve(),args.expected_commit,args.binary,args.binary_sha256)
        candidate=Candidate(rec,candidate_info['binary'],candidate_info['helper'])
        if args.action=='scenarios':
            env_config=output/'scenario-config.json';save(env_config,candidate_info)
            wrapper=output/'scenario-adapter';wrapper.write_text('#!'+sys.executable+'\nimport os,runpy\nos.environ["CODEINDEX_QA_CONFIG"]='+repr(str(env_config))+'\nrunpy.run_path('+repr(str(HERE/'scenario_adapter.py'))+',run_name="__main__")\n');wrapper.chmod(0o755)
            row,_=rec.command('scenarios',[sys.executable,str(QA/'scenarios/build.py'),'--root',str(output/'scenarios'),'--adapter',str(wrapper)])
            rec.check('scenario replay',row['exit']==0,{'product_gates':'See per-checkpoint adapter result; replay exit alone is not acceptance'})
            report['gaps'].append('Rollback/cancel before publication blocked; no public injection hook')
        else:
            cases=[json.loads(s) for s in (QA/'cases.seed.jsonl').read_text().splitlines()]
            for p in lock['projects']:
                index=output/'indexes'/p['id']/'index.sqlite'
                try:
                    result=corpus_project(candidate,p,roots[p['id']],index,inventories[p['id']],cases)
                except (ValueError,KeyError,TypeError,OSError) as exc:
                    result={'project':p['id'],'status':'FAIL','error':str(exc),'root':str(roots[p['id']]),'index':str(index)};rec.check(p['id'],False,result)
                report['projects'].append(result);save(output/'report.json',report)
        for p in lock['projects']:pinned_inventory(roots[p['id']],p['commit'],p['tree'])
        report['gaps']+=['Semantic seed answers not scored','CLI/MCP parity and host opening not exercised','Full acceptance requires independent review of query and scenario evidence']
        if any(c['status']=='FAIL' for c in rec.checks):report['status']='FAIL'
    except Exception as exc:
        report.update(status='FAIL',error=type(exc).__name__+': '+str(exc));rec.check('driver preflight/execution',False,report['error'])
    finally:
        report['checks_file']=str(output/'checks.json');save(output/'report.json',report)
    print(json.dumps({'status':report['status'],'report':str(output/'report.json')}))
    return 1 if report['status']=='FAIL' else 0
if __name__=='__main__':sys.exit(main())
