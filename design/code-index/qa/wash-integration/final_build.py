import concurrent.futures, hashlib, json, os, pathlib, subprocess, time

root = pathlib.Path('/home/mcloonan/wash/tmp/source-graph-ui')
out = pathlib.Path('/tmp/wash-source-final-build')
source = '4367db9e2480d5f79bd1cad2ca4350dca749994f'
def build(arch):
    env = os.environ.copy()
    env.update(GOTOOLCHAIN='go1.25.10', GOMODCACHE='/tmp/codeindex-contract-modcache', GOCACHE='/tmp/wash-m2-go-build', CGO_ENABLED='0', GOOS='linux', GOARCH=arch, GOWORK='off')
    records=[]
    for label, cwd, tags, toolchain in [('wash',root,'multicall,netgo,osusergo','go1.25.10'),('codeindex',root/'codeindex','netgo,osusergo','go1.26.8')]:
        env['GOTOOLCHAIN']=toolchain
        path=out/f'{label}-linux-{arch}'
        command=['go','build','-trimpath','-buildvcs=false','-ldflags=-s -w','-tags='+tags,'-o',str(path),'./cmd/'+label]
        start=time.monotonic()
        with (out/f'{label}-{arch}.log').open('wb') as log:
            p=subprocess.run(command,cwd=cwd,env=env,stdout=log,stderr=subprocess.STDOUT)
        record=dict(source=source,arch=arch,artifact=str(path),command=command,cwd=str(cwd),exit=p.returncode,seconds=time.monotonic()-start)
        if p.returncode==0:
            record.update(bytes=path.stat().st_size,sha256=hashlib.sha256(path.read_bytes()).hexdigest(),file=subprocess.check_output(['file',str(path)],text=True).strip(),buildinfo=subprocess.check_output(['go','version','-m',str(path)],env=env,text=True))
        records.append(record)
    return records
with concurrent.futures.ThreadPoolExecutor(max_workers=3) as pool:
    records=sum(pool.map(build,['amd64','arm64','riscv64']),[])
(out/'artifacts.json').write_text(json.dumps(records,indent=2)+'\n')
for r in records: print(r['arch'],pathlib.Path(r['artifact']).name,r['exit'],round(r['seconds'],2),r.get('sha256',''))
raise SystemExit(any(r['exit'] for r in records))
