#!/usr/bin/env python3
"""Create deterministic disposable sources. Optional adapter receives checkpoints as JSON."""
import argparse
import ast
import hashlib
import json
import os
from pathlib import Path
import stat
import subprocess

HERE = Path(__file__).resolve().parent
EPOCH_NS = 1700000000000000000

def digest(data):
    return hashlib.sha256(data).hexdigest()

def save(path, value):
    path.write_text(json.dumps(value, sort_keys=True, indent=2) + '\n')

def adapter_answer(raw):
    answer=json.loads(raw)
    if not isinstance(answer,dict):
        raise ValueError('Adapter response must be an object')
    if not isinstance(answer.get('status'),str) or answer['status'] not in ('PASS','FAIL','BLOCKED'):
        raise ValueError('Adapter status must be PASS, FAIL or BLOCKED')
    if not isinstance(answer.get('evidence'),list) or not all(isinstance(v,(str,dict)) for v in answer['evidence']):
        raise ValueError('Adapter evidence must be a list of strings or objects')
    if not isinstance(answer.get('gaps'),list) or not all(isinstance(v,str) for v in answer['gaps']):
        raise ValueError('Adapter gaps must be a list of strings')
    return answer

def safe_root(path):
    root = path.resolve()
    allowed = [Path('/tmp').resolve()]
    allowed += [Path(os.environ[k]).resolve() for k in ('WASH_RUNTIME_DIR', 'WASH_FIXTURES') if os.environ.get(k)]
    if not any(root != a and root.is_relative_to(a) for a in allowed):
        raise ValueError('Output must be a new child of /tmp, WASH_RUNTIME_DIR or WASH_FIXTURES')
    if root.exists():
        raise ValueError('Output already exists; use a fresh scratch path (never reset or delete existing roots)')
    return root

class Fixture:
    def __init__(self, base, recipe, base_files, adapter):
        self.folder = base / recipe['id']
        self.repo = self.folder / 'primary'
        self.repo.mkdir(parents=True)
        self.recipe = recipe
        self.adapter = adapter
        self.peers = {}
        self.exclusions = []
        self.commits = []
        self.checkpoints = []
        self.observations = []
        self.adapter_results = []
        self.env = {k:v for k,v in os.environ.items() if not k.startswith('GIT_')}
        self.env.update(GIT_CONFIG_NOSYSTEM='1', GIT_CONFIG_GLOBAL='/dev/null', LC_ALL='C', TZ='UTC',
                        GIT_AUTHOR_NAME='Fixture Author', GIT_AUTHOR_EMAIL='fixture@example.invalid',
                        GIT_COMMITTER_NAME='Fixture Author', GIT_COMMITTER_EMAIL='fixture@example.invalid')
        self.git('init', '-q', '--object-format=sha1', '-b', 'main')
        self.git('config','core.autocrlf','false')
        self.git('config','core.filemode','true')
        for path, text in base_files.items():
            self.write(path,text)
        self.commit('baseline')
        self.baseline = self.git('rev-parse','HEAD').stdout.decode().strip()
        self.checkpoint({'id':'before','expect':['Initial pinned synthetic sources. Publish baseline before applying later refresh requests.']})

    def git(self,*args,root=None,check=True):
        return subprocess.run(['git','-c','core.hooksPath=/dev/null','-c','commit.gpgSign=false',
                               '-C',str(root or self.repo),*args],env=self.env,capture_output=True,check=check)

    def path(self, path):
        result = self.repo / path
        if Path(path).is_absolute() or '..' in Path(path).parts or '.git' in Path(path).parts:
            raise ValueError('Unsafe recipe path')
        return result

    def write(self,path,text):
        target=self.path(path)
        target.parent.mkdir(parents=True,exist_ok=True)
        target.write_bytes(text.encode())
        target.chmod(0o644)
        os.utime(target,ns=(EPOCH_NS,EPOCH_NS))

    def normalize(self,root=None):
        for f in (root or self.repo).rglob('*'):
            if '.git' not in f.parts and f.is_file():
                f.chmod(0o644)
                os.utime(f,ns=(EPOCH_NS,EPOCH_NS))

    def date(self):
        value=f'{1700000000+len(self.commits)} +0000'
        self.env.update(GIT_AUTHOR_DATE=value,GIT_COMMITTER_DATE=value)

    def commit(self,message):
        self.date()
        self.git('add','-A')
        self.git('commit','-q','-m',message)
        self.commits.append(self.git('rev-parse','HEAD').stdout.decode().strip())
        self.normalize()

    def manifest(self,root):
        files=[]
        observed=[]
        for f in sorted(root.rglob('*')):
            if '.git' in f.relative_to(root).parts or not f.is_file():
                continue
            rel=f.relative_to(root).as_posix()
            data=f.read_bytes()
            s=f.stat()
            row={'path':rel,'sha256':digest(data),'size':s.st_size,'mtime_ns':s.st_mtime_ns,
                 'mode':stat.S_IMODE(s.st_mode),'eligible':rel not in self.exclusions}
            if f.suffix=='.py':
                try:
                    tree=ast.parse(data)
                    row['syntax']={'definitions':[{'name':n.name,'line':n.lineno,'parameters':[a.arg for a in n.args.args]} for n in ast.walk(tree) if isinstance(n,(ast.FunctionDef,ast.AsyncFunctionDef))],
                                   'imports':[ast.unparse(n) for n in ast.walk(tree) if isinstance(n,(ast.Import,ast.ImportFrom))],
                                   'calls':[{'text':ast.unparse(n.func),'line':n.lineno} for n in ast.walk(tree) if isinstance(n,ast.Call)]}
                except SyntaxError as e:
                    row['syntax']={'parse_error':{'line':e.lineno,'offset':e.offset},'definitions':'unknown'}
            files.append(row)
            observed.append({'path':rel,'inode':s.st_ino,'device':s.st_dev,'ctime_ns':s.st_ctime_ns,'mtime_ns':s.st_mtime_ns,'size':s.st_size})
        def out(*args):return self.git(*args,root=root).stdout.decode().rstrip('\n')
        head=out('rev-parse','HEAD')
        # Compare actual bytes to committed blobs, bypassing Git's index stat cache.
        head_files={}
        for entry in self.git('ls-tree','-rz',head,root=root).stdout.split(b'\0'):
            if not entry:
                continue
            metadata,path=entry.split(b'\t',1)
            mode,kind,oid=metadata.decode().split()
            if kind != 'blob' or mode not in ('100644','100755'):
                raise ValueError('Fixture oracle supports regular source files only')
            data=self.git('cat-file','blob',oid,root=root).stdout
            head_files[path.decode()]={'sha256':digest(data),'mode':mode}
        live_files={f['path']:{'sha256':f['sha256'],'mode':'100755' if f['mode'] & 0o111 else '100644'} for f in files}
        content_changes=[]
        for path in sorted(head_files.keys() | live_files.keys()):
            before,after=head_files.get(path),live_files.get(path)
            if before != after:
                content_changes.append({'path':path,'kind':'added' if before is None else 'deleted' if after is None else 'modified','before':before,'after':after})
        raw_status=self.git('status','--porcelain=v1','--untracked-files=all',root=root).stdout.decode()
        history=[]
        for line in out('rev-list','--parents','HEAD').splitlines():
            oid,*parents=line.split()
            changes=[]
            for ordinal,parent in enumerate(parents):
                delta=out('diff','--no-renames','--name-status',parent,oid).splitlines()
                changes.append({'parent_ordinal':ordinal,'parent':parent,'name_status':delta})
            if not parents:
                changes.append({'parent_ordinal':None,'parent':None,'base':'empty_tree','name_status':out('diff-tree','--root','--no-commit-id','--no-renames','--name-status','-r',oid).splitlines()})
            history.append({'commit':oid,'tree':out('rev-parse',oid+'^{tree}'),'parents':parents,'parent_changes':changes})
        probes=[]
        for rev in dict.fromkeys([self.baseline,head]):
            for path in ['alpha.py','never.py']:
                result=self.git('show',rev+':'+path,root=root,check=False)
                probes.append({'commit':rev,'path':path,'available':result.returncode==0,'sha256':digest(result.stdout) if result.returncode==0 else None})
        return {'files':files,'git':{'head':head,'tree':out('rev-parse','HEAD^{tree}'),
                'refs':out('for-each-ref','--format=%(refname) %(objectname)').splitlines(),
                'working_tree_changes':content_changes,
                'history':history,'known_objects_present':[{'commit':c,'present':self.git('cat-file','-e',c+'^{commit}',root=root,check=False).returncode==0} for c in self.commits],
                'path_probes':probes}},{'files':observed,'git_status_porcelain':raw_status}

    def checkpoint(self,step):
        states={}
        obs={}
        roots={'primary':self.repo,**self.peers}
        for name,root in roots.items():
            states[name],obs[name]=self.manifest(root)
        cp={'id':step['id'],'expect':step['expect'],'exclude_patterns':self.exclusions.copy(),
            'refresh_request':step.get('refresh_request','normal'),'roots':states}
        self.checkpoints.append(cp)
        self.observations.append({'id':step['id'],'roots':obs})
        request={'schema_version':1,'scenario':self.recipe['id'],'checkpoint':cp,
                 'live_roots':{k:str(v) for k,v in roots.items()},'index_root':str(self.folder/'indexes'),
                 'history_scope':'captured HEAD only','required_result_fields':['status','evidence','gaps']}
        failed=False
        if self.adapter:
            try:
                result=subprocess.run([self.adapter],input=json.dumps(request).encode(),capture_output=True,timeout=120)
            except subprocess.TimeoutExpired as exc:
                result=subprocess.CompletedProcess([self.adapter],124,exc.stdout or b'',exc.stderr or b'Adapter timeout')
            except OSError as exc:
                result=subprocess.CompletedProcess([self.adapter],127,b'',str(exc).encode())
            try:
                answer=adapter_answer(result.stdout)
            except (ValueError,TypeError) as exc:
                answer={'status':'FAIL','evidence':[],'gaps':['Invalid adapter response: '+str(exc)]}
            self.adapter_results.append({'checkpoint':step['id'],'exit':result.returncode,'result':answer,'stdout':result.stdout.decode(errors='replace'),'stderr':result.stderr.decode(errors='replace')})
            failed=bool(result.returncode or answer['status']=='FAIL')
        else:
            self.adapter_results.append({'checkpoint':step['id'],'result':{'status':'BLOCKED','evidence':[],'gaps':['No integrated index adapter supplied']}})
        save(self.folder/'manifest.json',self.checkpoints)
        save(self.folder/'metadata-observations.json',self.observations)
        save(self.folder/'adapter-results.json',self.adapter_results)
        if failed:
            raise RuntimeError('Adapter failed; retain scratch for diagnosis')

    def run(self):
        for step in self.recipe['steps']:
            op=step['op']
            if op=='checkpoint':self.checkpoint(step)
            elif op=='write':self.write(step['path'],step['text'])
            elif op=='touch':os.utime(self.path(step['path']),ns=(EPOCH_NS+10**9,EPOCH_NS+10**9))
            elif op=='delete':self.path(step['path']).unlink()
            elif op=='move':
                target=self.path(step['to']);target.parent.mkdir(parents=True,exist_ok=True)
                self.path(step['from']).rename(target)
            elif op=='exclude':self.exclusions=step['patterns']
            elif op=='commit':self.commit(step['message'])
            elif op=='branch':self.git('checkout','-q','-b',step['name'])
            elif op=='checkout':self.git('checkout','-q',step['name']);self.normalize()
            elif op=='merge':
                self.date();self.git('merge','-q','--no-ff','-m','two parent merge',step['name'])
                self.commits.append(self.git('rev-parse','HEAD').stdout.decode().strip());self.normalize()
            elif op=='rewind':self.git('reset','--hard',self.baseline);self.normalize()
            elif op=='clone':
                peer=self.folder/step['name']
                self.git('clone','-q','--no-hardlinks',str(self.repo),str(peer))
                self.peers[step['name']]=peer;self.normalize(peer)
            else:raise ValueError('Unknown operation '+op)
        return {'id':self.recipe['id'],'checkpoints':self.checkpoints}

def build(root,adapter=None):
    root=safe_root(root)
    recipe_data=(HERE/'recipes.json').read_bytes()
    recipes=json.loads(recipe_data)
    root.mkdir(parents=True)
    scenarios=[Fixture(root,r,recipes['base_files'],adapter).run() for r in recipes['scenarios']]
    result={'schema_version':2,'recipes_sha256':digest(recipe_data),'scope':'syntax/source facts only; no inferred resolved edges',
            'mtime_epoch_ns':EPOCH_NS,'scenarios':scenarios}
    save(root/'canonical.json',result)
    return result

if __name__=='__main__':
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--root',type=Path,required=True)
    parser.add_argument('--adapter',help='Executable accepting checkpoint JSON on stdin and returning status/evidence/gaps JSON; no shell')
    args=parser.parse_args()
    result=build(args.root,args.adapter)
    print(json.dumps({'scenarios':len(result['scenarios']),'canonical_sha256':digest((args.root/'canonical.json').read_bytes()),'index_execution':'adapter supplied' if args.adapter else 'BLOCKED'}))
