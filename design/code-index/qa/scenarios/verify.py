#!/usr/bin/env python3
"""Exercise fixture semantics and reproducibility without invoking an index."""
import argparse
import json
from pathlib import Path
import subprocess
import re
import time
import build

parser=argparse.ArgumentParser(description=__doc__)
parser.add_argument('--root',type=Path,required=True)
parser.add_argument('--repeats',type=int,default=3)
parser.add_argument('--timing',action='store_true',help='Observe same-second versus delayed ctime stat-cache behavior')
args=parser.parse_args()
if args.repeats < 2:parser.error('--repeats must be at least 2')
root=build.safe_root(args.root)
root.mkdir(parents=True)
a=build.build(root/'first')
b=build.build(root/'second')
checks=[]
def check(name,condition):
    if not condition:raise AssertionError(name)
    checks.append(name)
check('identical canonical manifests across independent builds',a==b)
for n in range(3,args.repeats+1):
    check('canonical equality build '+str(n),a==build.build(root/('repeat-'+str(n))))
# Force a misleading clean status independent of timing. Content oracle must see edit.
recipes=json.loads((build.HERE/'recipes.json').read_text())
fixture=build.Fixture(root,{'id':'stat-cache-regression','steps':[]},recipes['base_files'],None)
fixture.git('update-index','--assume-unchanged','alpha.py')
fixture.write('alpha.py','def value():\n    return 77\n')
canonical,observed=fixture.manifest(fixture.repo)
check('forced clean porcelain remains diagnostic',observed['git_status_porcelain']=='')
check('content oracle detects edit despite clean porcelain',len(canonical['git']['working_tree_changes'])==1 and canonical['git']['working_tree_changes'][0]['path']=='alpha.py' and canonical['git']['working_tree_changes'][0]['kind']=='modified')
check('porcelain excluded from canonical truth','status' not in canonical['git'] and 'git_status_porcelain' not in canonical['git'])
fixture.checkpoint({'id':'assume-unchanged-edited','expect':['Content change remains visible despite clean Git status.']})
s={r['id']:{c['id']:c for c in r['checkpoints']} for r in a['scenarios']}
def state(scenario,stage,repo='primary'):return s[scenario][stage]['roots'][repo]
def files(scenario,stage,repo='primary'):return {f['path']:f for f in state(scenario,stage,repo)['files']}
u=s['unchanged_touch']
check('unchanged complete source and Git state',u['before']['roots']==u['unchanged']['roots'])
x=files('unchanged_touch','before')['alpha.py'];y=files('unchanged_touch','touched')['alpha.py']
check('touch changes mtime only',x['mtime_ns']!=y['mtime_ns'] and {k:v for k,v in x.items() if k!='mtime_ns'}=={k:v for k,v in y.items() if k!='mtime_ns'})
x=files('same_size_restored_mtime','before')['alpha.py'];y=files('same_size_restored_mtime','edited')['alpha.py']
check('same size and restored mtime with different hash',x['size']==y['size'] and x['mtime_ns']==y['mtime_ns'] and x['sha256']!=y['sha256'])
f=files('rename_delete','renamed')['alpha.py']
check('same-size content delta preserved',state('same_size_restored_mtime','edited')['git']['working_tree_changes'][0]['kind']=='modified')
check('rename changes definition syntax',[d['name'] for d in f['syntax']['definitions']]==['renamed'])
check('delete removes path','alpha.py' not in files('rename_delete','deleted'))
check('deleted content delta preserved',state('rename_delete','deleted')['git']['working_tree_changes'][0]['kind']=='deleted')
check('caller source unchanged across deletion',files('rename_delete','before')['app.py']==files('rename_delete','deleted')['app.py'])
f=files('same_name_shadow','added')
check('same-name addition and parameter shadow',f['gamma.py']['syntax']['definitions'][0]['name']=='value' and f['shadow.py']['syntax']['definitions'][1]['parameters']==['value'] and f['shadow.py']['syntax']['calls'][0]['text']=='value')
f=files('import_target','redirected')['app.py']
check('import redirected with unchanged call syntax',f['syntax']['imports']==['from beta import value'] and f['syntax']['calls']==files('import_target','before')['app.py']['syntax']['calls'])
f=files('move_exclusion','moved')
check('move preserves bytes with new path','alpha.py' not in f and f['pkg/alpha.py']['sha256']==files('move_exclusion','before')['alpha.py']['sha256'])
f=files('move_exclusion','excluded')
check('exclusion changes eligibility without deleting bytes',not f['beta.py']['eligible'] and f['beta.py']['sha256']==files('move_exclusion','before')['beta.py']['sha256'])
check('independent checkout content delta preserved',state('independent_checkouts','diverged')['git']['working_tree_changes'][0]['path']=='alpha.py' and state('independent_checkouts','diverged','peer')['git']['working_tree_changes']==[])
check('independent checkout bytes remain baseline',files('independent_checkouts','diverged','peer')==files('independent_checkouts','before') and files('independent_checkouts','diverged')['alpha.py']['sha256']!=files('independent_checkouts','diverged','peer')['alpha.py']['sha256'])
root_commit=state('two_parent_merge','before')['git']['history'][0]
check('root commit has empty-tree additions oracle',root_commit['parents']==[] and root_commit['parent_changes']==[{'parent_ordinal':None,'parent':None,'base':'empty_tree','name_status':['A\talpha.py','A\tapp.py','A\tbeta.py']}])
h=state('two_parent_merge','merged')['git']['history'][0]
check('two ordered merge parents and distinct parent deltas',len(h['parents'])==2 and h['parent_changes'][0]['name_status']==['A\tside.py'] and h['parent_changes'][1]['name_status']==['A\tmain_only.py'])
h=state('fast_forward','extended')['git']['history']
check('fast-forward gains exactly one direct descendant',len(h)==2 and h[0]['parents']==[state('fast_forward','before')['git']['head']])
g=state('rewind_rewrite','rewound')['git']
old=state('rewind_rewrite','extended')['git']['head']
check('rewind removes reachable commit but retains object',g['head']==state('rewind_rewrite','before')['git']['head'] and old not in [c['commit'] for c in g['history']] and {'commit':old,'present':True} in g['known_objects_present'])
g=state('rewind_rewrite','rewritten')['git']
check('rewrite produces new sibling and excludes old history',len(g['history'])==2 and g['head']!=old and old not in [c['commit'] for c in g['history']])
g=state('historical_deleted_path','deleted')['git'];probes=g['path_probes']
check('historical deleted path available only before',[(p['available']) for p in probes if p['path']=='alpha.py']==[True,False])
check('nonexistent path unavailable at both revisions',all(not p['available'] for p in probes if p['path']=='never.py'))
f=files('failed_refresh','pending')
check('failed-refresh staging bytes and parse-error setup',f['alpha.py']['sha256']!=files('failed_refresh','before')['alpha.py']['sha256'] and 'parse_error' in f['broken.py']['syntax'])
check('failure and cancellation adapter requests explicit',s['failed_refresh']['pending']['refresh_request']=='fail_before_publish' and s['failed_refresh']['cancelled']['refresh_request']=='cancel_before_publish')
check('all index runs marked BLOCKED',all(r['result']['status']=='BLOCKED' for path in (root/'first').glob('*/adapter-results.json') for r in json.loads(path.read_text())))
rejected=False
try:build.build(root/'first')
except ValueError:rejected=True
check('existing output refused',rejected)
for bad in ['/home/mcloonan/redoubt/new-fixture','/home/mcloonan/wash/tmp/source-graph-corpus/new-fixture']:
    rejected=False
    try:build.safe_root(Path(bad))
    except ValueError:rejected=True
    check('protected path refused '+bad,rejected)
fsck=[]
for repo in sorted((root/'first').glob('*/primary'))+sorted((root/'first').glob('*/peer')):
    result=subprocess.run(['git','-C',str(repo),'fsck','--connectivity-only','--no-dangling'],capture_output=True,text=True)
    check('Git connectivity '+str(repo.relative_to(root/'first')),result.returncode==0)
    fsck.append({'repo':str(repo.relative_to(root/'first')),'exit':result.returncode,'stdout':result.stdout,'stderr':result.stderr})
timing=None
if args.timing:
    # Same-size source bytes and old restored mtime; only real ctime advances.
    # Align attempts so creation and immediate edit share the index ctime second.
    for attempt in range(3):
        time.sleep(1.05-(time.time()%1))
        timed=build.Fixture(root,{'id':'timing-'+str(attempt),'steps':[]},recipes['base_files'],None)
        debug=timed.git('ls-files','--debug','alpha.py').stdout.decode()
        seconds,nanoseconds=map(int,re.search(r'ctime: (\d+):(\d+)',debug).groups())
        timed.write('alpha.py','def value():\n    return 77\n')
        immediate,immediate_obs=timed.manifest(timed.repo)
        immediate_stat=next(f for f in immediate_obs['files'] if f['path']=='alpha.py')
        if immediate_stat['ctime_ns']//10**9==seconds:
            break
    else:
        raise AssertionError('Unable to prepare same-second ctime probe in three attempts')
    check('timing probe changes ctime nanoseconds within same second',immediate_stat['ctime_ns']!=seconds*10**9+nanoseconds)
    check('timing probe immediate bytes remain visible',immediate['git']['working_tree_changes'][0]['kind']=='modified')
    time.sleep(1.1)
    timed.write('alpha.py','def value():\n    return 88\n')
    delayed,delayed_obs=timed.manifest(timed.repo)
    delayed_stat=next(f for f in delayed_obs['files'] if f['path']=='alpha.py')
    check('delayed probe crosses ctime second',delayed_stat['ctime_ns']//10**9>seconds)
    check('delayed Git status observes changed bytes',delayed_obs['git_status_porcelain']==' M alpha.py\n')
    check('delayed content change remains visible',delayed['git']['working_tree_changes'][0]['kind']=='modified')
    timing={'index_debug_before':debug,'immediate':{'manifest':immediate,'observations':immediate_obs},'delayed':{'manifest':delayed,'observations':delayed_obs},'same_second_status_detected_edit':bool(immediate_obs['git_status_porcelain']),'note':'Immediate detection can vary with Git/filesystem stat precision; delayed detection and content changes are required.'}
    build.save(root/'timing-evidence.json',timing)
report={'status':'PASS','checks':checks,'check_count':len(checks),'repeated_builds':args.repeats,'timing':timing,'scenario_count':len(s),'checkpoint_count':sum(len(c) for c in s.values()),'canonical_sha256':build.digest((root/'first/canonical.json').read_bytes()),'git_connectivity':fsck,'index_acceptance':'BLOCKED; no adapter or integrated implementation'}
build.save(root/'verification.json',report)
print(json.dumps(report,indent=2))
