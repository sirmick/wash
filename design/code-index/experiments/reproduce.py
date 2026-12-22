"""Run in an isolated work directory; downloads pinned public Go dependencies.

python3 reproduce.py --wash /path/to/wash --work /tmp/code-index-repeat
Requires Go 1.26.8+, Git, Python3, a host C compiler and /usr/bin/time.
Go auto-toolchain downloads 1.26.11 for the pinned native comparison module.
"""
import argparse,json,os,pathlib,shutil,subprocess

PINS={
 'gotreesitter':('https://github.com/odvcencio/gotreesitter.git','da7c6cf2afe6bcfca15fb53df9dd430fdb5afe07'),
 'canopy':('https://github.com/odvcencio/canopy.git','666be2a20be17f7c9d1a0dfec20d5abfe0d0a610'),
 'cymbal':('https://github.com/1broseidon/cymbal.git','bbc71bb57d78d61ce9d087e0661d13a0d9fea414'),
}
def main():
    ap=argparse.ArgumentParser();ap.add_argument('--wash',required=True);ap.add_argument('--work',required=True);args=ap.parse_args()
    source=pathlib.Path(__file__).resolve().parent;work=pathlib.Path(args.work).resolve()
    if work.exists() and any(work.iterdir()):raise SystemExit('Use a new or empty work directory')
    work.mkdir(parents=True,exist_ok=True);deps=work/'deps';deps.mkdir()
    def call(cmd,**kw):subprocess.run(cmd,check=True,**kw)
    for name,(url,rev) in PINS.items():
        target=deps/name;call(['git','init','-q',str(target)])
        call(['git','-C',str(target),'fetch','--depth=1',url,rev]);call(['git','-C',str(target),'checkout','--detach','-q','FETCH_HEAD'])
    for n in ['main.go','canopy.go','tags.go','native.go','sqlite_check.go','experiment.py','storage_history.py','supplementary.py']:
        shutil.copy2(source/n,work/n)
    for n in ['go.sum']:
        if (source/n).exists():shutil.copy2(source/n,work/n)
    (work/'go.mod').write_text(f'''module wash-index-lab
go 1.26.0
require (
 github.com/odvcencio/gotreesitter v0.0.0
 m31labs.dev/canopy v0.0.0
 modernc.org/sqlite v1.46.1
)
replace github.com/odvcencio/gotreesitter => {json.dumps(str(deps/'gotreesitter'))}
replace m31labs.dev/canopy => {json.dumps(str(deps/'canopy'))}
''')
    env=os.environ|{'GOMODCACHE':str(work/'modcache'),'GOCACHE':str(work/'buildcache'),'WASH_REPO':str(pathlib.Path(args.wash).resolve())}
    def build(output,tags='',extra=None):
        cmd=['go','build','-buildvcs=false','-mod=mod','-trimpath','-ldflags=-s -w','-o',output]
        if tags:cmd+=['-tags='+tags]
        cmd+=['.'];call(cmd,cwd=work,env=env|{'CGO_ENABLED':'0'}|(extra or {}))
    build('canopy-probe');build('tags-probe','tags');build('combined-probe','tags,sqlite')
    for arch in ['arm64','riscv64']:build('combined-'+arch,'tags,sqlite',{'GOOS':'linux','GOARCH':arch})
    call(['go','build','-race','-buildvcs=false','-mod=mod','-o','canopy-race','.'],cwd=work,env=env|{'CGO_ENABLED':'1'})
    native=work/'native';native.mkdir()
    for n in ['main.go','native.go']:shutil.copy2(work/n,native/n)
    (native/'go.mod').write_text(f'module native-probe\ngo 1.26.11\nrequire github.com/1broseidon/cymbal v0.0.0\nreplace github.com/1broseidon/cymbal => {json.dumps(str(deps/"cymbal"))}\n')
    call(['go','build','-buildvcs=false','-mod=mod','-trimpath','-ldflags=-s -w','-tags=native','-o',str(work/'cymbal-probe'),'.'],cwd=native,env=env|{'CGO_ENABLED':'1','GOTOOLCHAIN':'auto'})
    for binary in ['canopy-probe','tags-probe','cymbal-probe']:
        with (work/(binary+'.log')).open('w') as log:call(['python3','experiment.py','./'+binary],cwd=work,env=env,stdout=log)
    call(['python3','storage_history.py'],cwd=work,env=env)
    call(['python3','supplementary.py'],cwd=work,env=env)
    print('Results:',work/'results')

if __name__=='__main__':main()
