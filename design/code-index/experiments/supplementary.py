"""Additional relocation, cache and native-diagnostic experiments."""
import json,os,pathlib,shutil,subprocess,tempfile
import experiment

def main():
    root=pathlib.Path(__file__).resolve().parent;out={}
    for name in ['canopy-probe','tags-probe','cymbal-probe']:
        binary=root/name;paths=sorted(experiment.FIX.iterdir())
        original=json.loads((root/'results'/(name+'-fixtures.json')).read_text())
        with tempfile.TemporaryDirectory(prefix='wash-index-relocated-') as t:
            p=pathlib.Path(t)
            for f in paths:shutil.copy2(f,p/f.name)
            _,rows=experiment.run(binary,sorted(p.iterdir()),name+'-relocated')
            norm=lambda rs:[dict(r,path=pathlib.Path(r['path']).name) for r in rs]
            out[name]={'relocated_equal':norm(original)==norm(rows)}
        if name!='cymbal-probe':
            saved={k:os.environ.get(k) for k in ['GOMEMLIMIT','GOTREESITTER_GRAMMAR_CACHE_LIMIT']}
            os.environ['GOMEMLIMIT']='128MiB';os.environ['GOTREESITTER_GRAMMAR_CACHE_LIMIT']='2'
            m,rows=experiment.run(binary,paths,name+'-bounded')
            out[name]['bounded_metrics']=m;out[name]['bounded_equal']=rows==original
            for k,v in saved.items():
                if v is None:os.environ.pop(k,None)
                else:os.environ[k]=v
    (root/'results'/'relocation-cache.json').write_text(json.dumps(out,indent=2))
    paths=[r['path'] for r in json.loads((root/'results'/'corpus.json').read_text())]
    raw=subprocess.check_output([str(root/'cymbal-probe'),*paths],env=os.environ|{'PROBE_DIAGNOSTICS':'1'})
    a={r['path']:r for r in json.loads((root/'results'/'canopy-probe-corpus.json').read_text())};b=json.loads(raw)
    s={'native_syntax_errors':sum(bool(x.get('syntax_errors')) for x in b),'pure_go_syntax_errors':sum(bool(x.get('syntax_errors')) for x in a.values()),'differences':[{'path':x['path'],'native':x.get('syntax_errors'),'pure_go':a[x['path']].get('syntax_errors')} for x in b if x.get('syntax_errors')!=a[x['path']].get('syntax_errors')]}
    (root/'results'/'parser-diagnostics-summary.json').write_text(json.dumps(s,indent=2))
    m,_=experiment.run(root/'canopy-race',list(map(pathlib.Path,paths)),'canopy-race-corpus',4)
    (root/'results'/'race-summary.json').write_text(json.dumps(m,indent=2))

if __name__=='__main__':main()
