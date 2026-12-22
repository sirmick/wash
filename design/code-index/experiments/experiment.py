"""Reproducible parser/extractor experiments; no Wash runtime changes."""
import hashlib, json, pathlib, random, subprocess, sys, os

ROOT=pathlib.Path(__file__).resolve().parent
WASH=pathlib.Path(os.environ.get('WASH_REPO','/home/mcloonan/wash'))
OUT=ROOT/'results'; OUT.mkdir(exist_ok=True)
FIX=ROOT/'fixtures'; FIX.mkdir(exist_ok=True)
CASES={
 'sample.go': ('package demo\nimport "fmt"\nfunc helper() {}\nfunc caller() { helper(); fmt.Println("hi") }\n', ['helper','caller'], ['helper','Println']),
 'sample.ts': ('import {other} from "./other";\nexport function helper() {}\nexport function caller(){ helper(); other(); }\n', ['helper','caller'], ['helper','other']),
 'sample.tsx': ('import {createSignal} from "solid-js";\nfunction helper(){return 1;}\nexport function View(){ const [n] = createSignal(helper()); return <div>{n()}</div>; }\n', ['helper','View'], ['helper','createSignal','n']),
 'sample.js': ('import {other} from "./other.js";\nfunction helper() {}\nfunction caller(){ helper(); other(); }\n', ['helper','caller'], ['helper','other']),
 'sample.py': ('import os\ndef helper():\n    return 1\ndef caller():\n    return helper()\n', ['helper','caller'], ['helper']),
 'sample.c': ('#include <stdio.h>\nint helper(void){return 1;}\nint caller(void){return helper();}\n', ['helper','caller'], ['helper']),
 'sample.cpp': ('#include <string>\nint helper(){return 1;}\nclass Service { public: int caller(){return helper();} };\n', ['helper','Service','caller'], ['helper']),
 'sample.rs': ('use std::fmt;\nfn helper() -> i32 { 1 }\nfn caller() -> i32 { helper() }\n', ['helper','caller'], ['helper']),
 'Sample.java': ('import java.util.List;\nclass Sample { int helper(){return 1;} int caller(){return helper();} }\n', ['Sample','helper','caller'], ['helper']),
 'Sample.cs': ('using System;\nclass Sample { int helper(){return 1;} int caller(){return helper();} }\n', ['Sample','helper','caller'], ['helper']),
 'sample.kt': ('import kotlin.collections.List\nfun helper(): Int = 1\nfun caller(): Int = helper()\n', ['helper','caller'], ['helper']),
 'sample.rb': ('require "json"\ndef helper\n  1\nend\ndef caller\n  helper()\nend\n', ['helper','caller'], ['helper']),
 'sample.php': ('<?php\nfunction helper(){return 1;}\nfunction caller(){return helper();}\n', ['helper','caller'], ['helper']),
 'sample.lua': ('local function helper() return 1 end\nfunction caller() return helper() end\n', ['helper','caller'], ['helper']),
 'sample.sh': ('#!/bin/sh\nhelper() { echo hi; }\ncaller() { helper; }\n', ['helper','caller'], ['helper']),
 'sample.swift': ('import Foundation\nfunc helper() -> Int { return 1 }\nfunc caller() -> Int { return helper() }\n', ['helper','caller'], ['helper']),
 'broken.go': ('package demo\nfunc intact() {}\nfunc broken( {\n', ['intact'], []),
 'unicode.py': ('def café():\n    return 1\ndef caller():\n    return café()\n', ['café','caller'], ['café']),
 'shadow.py': ('def helper():\n    return 1\ndef caller(helper):\n    return helper()\n', ['helper','caller'], ['helper']),
}
for name,(src,_,_) in CASES.items(): (FIX/name).write_text(src)

def run(binary, paths, label, workers=1, timeout=90):
    metrics=OUT/(label+'.time.json')
    cmd=['/usr/bin/time','-f','{"elapsed_seconds":%e,"max_rss_kib":%M}','-o',str(metrics),str(binary),'-workers',str(workers),*map(str,paths)]
    try: p=subprocess.run(cmd,capture_output=True,timeout=timeout)
    except subprocess.TimeoutExpired:
        return {'failure':'timeout'},None
    (OUT/(label+'.stderr')).write_bytes(p.stderr)
    if p.returncode: return {'failure':p.stderr.decode(errors='replace')[-1500:],'exit':p.returncode},None
    (OUT/(label+'.json')).write_bytes(p.stdout)
    m=json.loads(metrics.read_text());m['output_sha256']=hashlib.sha256(p.stdout).hexdigest()
    return m,json.loads(p.stdout)

def evaluate(binary):
    name=binary.name; paths=sorted(FIX.iterdir()); summary={'binary_bytes':binary.stat().st_size}
    m,rows=run(binary,paths,name+'-fixtures');summary['fixtures_metrics']=m
    if rows is None:return summary
    coverage=[]
    for r in rows:
        key=pathlib.Path(r['path']).name; expected_defs=CASES[key][1];expected_calls=CASES[key][2]
        defs={x['name'] for x in r['definitions']};calls={x['name'] for x in r['calls']}
        coverage.append({'file':key,'language':r['language'],'error':r.get('error'),'syntax_errors':r.get('syntax_errors'),
            'missing_definitions':sorted(set(expected_defs)-defs),'missing_calls':sorted(set(expected_calls)-calls),
            'definitions':sorted(defs),'calls':sorted(calls),'imports':r['imports']})
    summary['coverage']=coverage
    shuffled=paths[:];random.Random(42).shuffle(shuffled)
    m2,_=run(binary,shuffled,name+'-fixtures-reordered',4)
    summary['fixture_order_and_workers_equal']=m.get('output_sha256')==m2.get('output_sha256')
    candidates=subprocess.check_output(['git','ls-files','*.go','*.tsx','*.ts','*.py','*.c','*.cpp','*.sh'],cwd=WASH,text=True).splitlines()
    buckets={};corpus=[]
    for p in candidates:
        if any(x in p for x in ['third_party/','node_modules/','testdata/','.gen.','_test.go','.test.','.ctest.']):continue
        ext=pathlib.Path(p).suffix
        if buckets.get(ext,0)>=40:continue
        path=WASH/p
        if path.stat().st_size>500_000:continue
        buckets[ext]=buckets.get(ext,0)+1;corpus.append(path)
    (OUT/'corpus.json').write_text(json.dumps([{'path':str(p),'bytes':p.stat().st_size,'sha256':hashlib.sha256(p.read_bytes()).hexdigest()} for p in corpus],indent=2))
    summary['corpus_files']=len(corpus);summary['corpus_bytes']=sum(p.stat().st_size for p in corpus)
    m,rows=run(binary,corpus,name+'-corpus');summary['corpus_metrics']=m
    if rows is not None:
        summary['corpus_errors']=[{'path':r['path'],'error':r.get('error'),'syntax_errors':r.get('syntax_errors')} for r in rows if r.get('error') or r.get('syntax_errors')]
        summary['corpus_definitions']=sum(len(r['definitions']) for r in rows);summary['corpus_calls']=sum(len(r['calls']) for r in rows)
    m2,_=run(binary,list(reversed(corpus)),name+'-corpus-reordered',4)
    summary['corpus_order_and_workers_equal']=m.get('output_sha256')==m2.get('output_sha256')
    (ROOT/'stress').mkdir(exist_ok=True);stress=ROOT/'stress'/'generated.go';stress.write_text('package stress\n'+''.join(f'func F{i}() int {{ return {i} }}\n' for i in range(10000)))
    m,rows=run(binary,[stress],name+'-stress');summary['stress_metrics']=m;summary['stress_bytes']=stress.stat().st_size
    if rows:summary['stress_definitions']=len(rows[0]['definitions']);summary['stress_error']=rows[0].get('error')
    return summary

if __name__=='__main__':
    for arg in sys.argv[1:]:
        binary=pathlib.Path(arg).resolve();summary=evaluate(binary)
        (OUT/(binary.name+'-summary.json')).write_text(json.dumps(summary,indent=2))
        print(json.dumps(summary,indent=2))
