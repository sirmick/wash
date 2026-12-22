#!/usr/bin/env python3
"""Regression checks for persisted adapter failures, including optimized Python."""
import argparse
import json
import os
from pathlib import Path
import subprocess
import sys
import build

parser=argparse.ArgumentParser(description=__doc__)
parser.add_argument('--root',type=Path,required=True)
args=parser.parse_args()
root=build.safe_root(args.root)
root.mkdir(parents=True)
env={**os.environ,'PYTHONDONTWRITEBYTECODE':'1'}
checks=[]

def check(name,condition):
    if not condition:
        raise AssertionError(name)
    checks.append(name)

cases={
    'missing':None,
    'not-executable':'{}',
    'not-json':'invalid-json',
    'not-object':'[]',
    'missing-key':'{"status":"PASS","evidence":[]}',
    'bad-status':'{"status":[],"evidence":[],"gaps":[]}',
    'evidence-not-list':'{"status":"PASS","evidence":"claimed","gaps":[]}',
    'evidence-bad-item':'{"status":"PASS","evidence":[7],"gaps":[]}',
    'gaps-not-list':'{"status":"BLOCKED","evidence":[],"gaps":{}}',
    'gaps-bad-item':'{"status":"BLOCKED","evidence":[],"gaps":[{}]}'
}
records=[]
for optimized in (False,True):
    for name,response in cases.items():
        adapter=root/(name+'-adapter')
        if response is not None:
            adapter.write_text('#!/usr/bin/env python3\nprint('+repr(response)+')\n')
            adapter.chmod(0o644 if name=='not-executable' else 0o755)
        output=root/(name+('-optimized' if optimized else '-normal'))
        command=[sys.executable]+(['-O'] if optimized else [])+[str(build.HERE/'build.py'),'--root',str(output),'--adapter',str(adapter)]
        result=subprocess.run(command,capture_output=True,text=True,env=env)
        checkpoint=output/'unchanged_touch'
        answer=json.loads((checkpoint/'adapter-results.json').read_text())[0]
        check(output.name+' stops and persists FAIL',result.returncode==1 and answer['result']['status']=='FAIL')
        check(output.name+' preserves checkpoint and observations',len(json.loads((checkpoint/'manifest.json').read_text()))==1 and len(json.loads((checkpoint/'metadata-observations.json').read_text()))==1)
        if name in ('missing','not-executable'):
            check(output.name+' preserves launch OSError',answer['exit']==127 and bool(answer['stderr']))
        else:
            check(output.name+' preserves original output',answer['stdout']==response+'\n')
        records.append({'case':name,'optimized':optimized,'builder_exit':result.returncode,'adapter_result':answer})
# Exercise valid shape through the same explicit validator under this interpreter.
for status in ('PASS','FAIL','BLOCKED'):
    value={'status':status,'evidence':['path',{'command':'example'}],'gaps':['not an index test']}
    check('accept valid '+status,build.adapter_answer(json.dumps(value))==value)
report={'status':'PASS','check_count':len(checks),'checks':checks,'records':records,'index_executed':False}
build.save(root/'verification.json',report)
print(json.dumps({'status':'PASS','checks':len(checks),'report':str(root/'verification.json')}))
