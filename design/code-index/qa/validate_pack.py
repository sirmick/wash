"""Validate frozen QA evidence using Git objects, without changing checkouts.

python3 validate_pack.py --roots /path/to/roots.json
roots.json maps project IDs to local repositories containing the pinned objects.
This checks evidence integrity, not the semantic correctness of draft rubrics.
"""
import argparse,hashlib,json,pathlib,subprocess,sys

def sha(data):return hashlib.sha256(data).hexdigest()
def canonical(data):return json.dumps(data,sort_keys=True,separators=(',',':')).encode()
def validate(pack,roots):
    lock=json.loads((pack/'corpus.lock.json').read_text());projects={p['id']:p for p in lock['projects']}
    cases=[json.loads(x) for x in (pack/'cases.seed.jsonl').read_text().splitlines() if x.strip()]
    cache={};evidence_count=0
    def git(project,*args):
        return subprocess.check_output(['git','-C',roots[project],*args],stderr=subprocess.PIPE)
    def content(project,commit,path):
        key=(project,commit,path)
        if key not in cache:cache[key]=git(project,'show',commit+':'+path)
        return cache[key]
    for id,p in projects.items():
        if id not in roots:raise ValueError(f'Missing repository mapping: {id}')
        tree=git(id,'rev-parse',p['commit']+'^{tree}').decode().strip()
        if tree!=p['tree']:raise ValueError(f'Tree mismatch: {id}')
        for doc in p['documents']:
            if sha(content(id,p['commit'],doc['path']))!=doc['sha256']:raise ValueError(f'Document mismatch: {id}/{doc["path"]}')
    ids=set()
    for c in cases:
        if c['id'] in ids:raise ValueError(f'Duplicate case: {c["id"]}')
        ids.add(c['id']);project=c['project']
        if c['commit']!=projects[project]['commit']:raise ValueError(f'Case snapshot mismatch: {c["id"]}')
        if c['split']!='development_seed' or c['gold_review']['independent_reviewed']:raise ValueError('Seed review status changed; version/promote the suite explicitly')
        saved=c['case_sha256'];raw={k:v for k,v in c.items() if k!='case_sha256'}
        if sha(canonical(raw))!=saved:raise ValueError(f'Case digest mismatch: {c["id"]}')
        h=c['history_window']
        if h:
            actual=[x for x in git(project,'diff-tree','--no-commit-id','--name-only','-r',h['before'],h['after']).decode().splitlines()]
            if actual!=h['changed_paths']:raise ValueError(f'History path mismatch: {c["id"]}')
            parents=git(project,'rev-list','--parents','-n','1',h['after']).decode().split()[1:]
            if h['before'] not in parents:raise ValueError(f'History window is not parent-relative: {c["id"]}')
        for e in c['evidence']:
            data=content(project,e['commit'],e['path'])
            if sha(data)!=e['file_sha256']:raise ValueError(f'Evidence hash mismatch: {c["id"]}/{e["path"]}')
            lines=data.decode().splitlines();start=e['line_start'];end=e['line_end']
            if not 1<=start<=end<=len(lines):raise ValueError(f'Evidence range invalid: {c["id"]}')
            if e['anchor'] not in lines[start-1]:raise ValueError(f'Evidence anchor moved: {c["id"]}')
            if sha(('\n'.join(lines[start-1:end])+'\n').encode())!=e['span_sha256']:raise ValueError(f'Evidence span mismatch: {c["id"]}')
            evidence_count+=1
    return {'suite':lock['suite'],'projects':len(projects),'seed_cases':len(cases),'evidence_anchors':evidence_count,'history_seed_cases':sum(bool(c['history_window']) for c in cases),'structural_validation':'passed','semantic_gold_status':'draft_requires_independent_review','inference_runs':0}

def main():
    ap=argparse.ArgumentParser();ap.add_argument('--roots',required=True);ap.add_argument('--pack',default=str(pathlib.Path(__file__).resolve().parent));ap.add_argument('--report');args=ap.parse_args()
    try:r=validate(pathlib.Path(args.pack),json.loads(pathlib.Path(args.roots).read_text()))
    except (ValueError,KeyError,subprocess.CalledProcessError) as e:print(str(e),file=sys.stderr);raise SystemExit(1)
    data=json.dumps(r,indent=2)+'\n'
    if args.report:pathlib.Path(args.report).write_text(data)
    print(data,end='')

if __name__=='__main__':main()
