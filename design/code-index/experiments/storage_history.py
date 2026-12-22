"""Executable model tests for proposed publication/GC and Git ingestion.

This deliberately uses a tiny synthetic resolver and Python SQLite. It tests
storage invariants, not a production resolver or the Go driver's concurrency.
"""
import hashlib,json,os,pathlib,random,sqlite3,subprocess,tempfile,sys

ROOT=pathlib.Path(__file__).resolve().parent
checks=[]
def check(name,condition):
    if not condition:raise AssertionError(name)
    checks.append(name)
def canonical(x):return json.dumps(x,sort_keys=True,separators=(',',':'),ensure_ascii=False)
def digest(x):return hashlib.sha256(canonical(x).encode()).hexdigest()

class Model:
    def __init__(self,path):
        self.db=sqlite3.connect(path,isolation_level=None)
        self.db.execute('PRAGMA journal_mode=WAL')
        self.db.executescript('''
        CREATE TABLE facts(id TEXT PRIMARY KEY,payload TEXT NOT NULL);
        CREATE TABLE generations(id TEXT PRIMARY KEY,manifest TEXT NOT NULL);
        CREATE TABLE active(id TEXT);
        CREATE TABLE pins(id TEXT PRIMARY KEY);
        CREATE TABLE edges(src TEXT,target TEXT,name TEXT,PRIMARY KEY(src,target,name));
        CREATE VIRTUAL TABLE source USING fts5(path UNINDEXED,text);
        ''')
    def publish(self,files,fail=False):
        manifest={p:digest(f) for p,f in sorted(files.items())}; gen=digest(manifest)
        try:
            self.db.execute('BEGIN IMMEDIATE')
            for p,f in sorted(files.items()):self.db.execute('INSERT OR IGNORE INTO facts VALUES(?,?)',(manifest[p],canonical(f)))
            self.db.execute('INSERT OR IGNORE INTO generations VALUES(?,?)',(gen,canonical(manifest)))
            self.db.execute('DELETE FROM edges');self.db.execute('DELETE FROM source')
            definitions={}
            for p,f in sorted(files.items()):
                for n in f['defs']:definitions.setdefault(n,[]).append(p)
                self.db.execute('INSERT INTO source(path,text) VALUES(?,?)',(p,f['text']))
            for p,f in sorted(files.items()):
                for n in f['refs']:
                    # Global-name-only model: ambiguous matches deliberately unresolved.
                    targets=definitions.get(n,[])
                    if len(targets)==1:self.db.execute('INSERT OR IGNORE INTO edges VALUES(?,?,?)',(p,targets[0],n))
            if fail:raise RuntimeError('injected before publication')
            self.db.execute('DELETE FROM active');self.db.execute('INSERT INTO active VALUES(?)',(gen,));self.db.execute('COMMIT')
        except BaseException:
            self.db.execute('ROLLBACK');raise
        return gen
    def export(self):
        row=self.db.execute('SELECT id FROM active').fetchone()
        return {'generation':row[0] if row else None,'files':self.db.execute('SELECT path,text FROM source ORDER BY path').fetchall(),
                'edges':self.db.execute('SELECT * FROM edges ORDER BY src,target,name').fetchall()}
    def query(self):return self.db.execute("SELECT path,bm25(source) FROM source WHERE source MATCH 'helper' ORDER BY bm25(source),path").fetchall()
    def gc(self):
        with self.db:
            self.db.execute('BEGIN IMMEDIATE')
            self.db.execute('DELETE FROM generations WHERE id NOT IN (SELECT id FROM active UNION SELECT id FROM pins)')
            live=set()
            for (m,) in self.db.execute('SELECT manifest FROM generations'):live.update(json.loads(m).values())
            for (fid,) in list(self.db.execute('SELECT id FROM facts')):
                if fid not in live:self.db.execute('DELETE FROM facts WHERE id=?',(fid,))
            self.db.execute('COMMIT')

def storage_tests(tmp):
    m=Model(tmp/'model.db')
    f={'a.go':{'defs':['caller'],'refs':['helper'],'text':'caller helper'},'b.go':{'defs':['helper'],'refs':[],'text':'helper implementation'}}
    g1=m.publish(f);check('initial resolved edge',len(m.export()['edges'])==1)
    m.db.execute('INSERT INTO pins VALUES(?)',(g1,))
    reader=sqlite3.connect(tmp/'model.db',isolation_level=None);reader.execute('BEGIN');old=reader.execute('SELECT id FROM active').fetchone()[0]
    f['c.go']={'defs':['helper'],'refs':[],'text':'helper duplicate'};g2=m.publish(f)
    check('new definition invalidates unchanged caller',m.export()['edges']==[])
    check('reader retains old generation',reader.execute('SELECT id FROM active').fetchone()[0]==old and old!=g2)
    before=m.export();q=m.query();m.gc()
    check('GC keeps pinned generation',m.db.execute('SELECT count(*) FROM generations WHERE id=?',(g1,)).fetchone()[0]==1)
    check('GC does not alter active graph or ranking',before==m.export() and q==m.query())
    reader.execute('COMMIT');reader.close();m.db.execute('DELETE FROM pins');m.gc()
    check('unpin allows generation collection',m.db.execute('SELECT count(*) FROM generations WHERE id=?',(g1,)).fetchone()[0]==0)
    try:m.publish({},fail=True)
    except RuntimeError:pass
    check('failed publication preserves graph and FTS',before==m.export() and q==m.query())
    del f['c.go'];m.publish(f);check('removed ambiguity restores edge',len(m.export()['edges'])==1)
    randomizer=random.Random(431);files=dict(f)
    for step in range(100):
        path=f'f{randomizer.randrange(8)}.go'
        if randomizer.randrange(4)==0:files.pop(path,None)
        else:files[path]={'defs':[f'n{randomizer.randrange(4)}'],'refs':[f'n{randomizer.randrange(4)}'],'text':'helper '+str(randomizer.randrange(100))}
        m.publish(files);fresh=Model(':memory:');fresh.publish(dict(reversed(list(files.items()))))
        check(f'clean equivalence edit {step}',m.export()==fresh.export() and m.query()==fresh.query());fresh.db.close()
        if step%7==0:m.gc()
    before=m.export();q=m.query();m.gc();m.db.execute('PRAGMA wal_checkpoint(TRUNCATE)');m.db.execute('VACUUM')
    check('physical vacuum preserves graph and ranking',before==m.export() and q==m.query())
    subprocess.run([sys.executable,'-c',"import sqlite3,os,sys;d=sqlite3.connect(sys.argv[1],isolation_level=None);d.execute('BEGIN IMMEDIATE');d.execute('DELETE FROM active');os._exit(17)",str(tmp/'model.db')],check=False)
    check('process exit before commit preserves published state',before==m.export() and q==m.query())
    m.db.close()
    # Demonstrate the ranking trap when historical rows share the active FTS corpus.
    db=sqlite3.connect(':memory:');db.execute('CREATE VIRTUAL TABLE mixed USING fts5(path,text)')
    db.executemany('INSERT INTO mixed VALUES(?,?)',[('active-a','helper helper'),('active-b','helper other')])
    q=lambda:db.execute("SELECT path,bm25(mixed) FROM mixed WHERE mixed MATCH 'helper' AND path LIKE 'active-%' ORDER BY path").fetchall()
    before=q();db.executemany('INSERT INTO mixed VALUES(?,?)',[(f'old-{i}','other '*50) for i in range(20)])
    check('filtered historical documents still alter BM25',before!=q());db.close()

def git_tests(tmp):
    repo=tmp/'repo';repo.mkdir()
    env=os.environ|{'GIT_CONFIG_NOSYSTEM':'1','GIT_CONFIG_GLOBAL':'/dev/null','GIT_AUTHOR_NAME':'Fixture','GIT_AUTHOR_EMAIL':'fixture@example.invalid','GIT_COMMITTER_NAME':'Fixture','GIT_COMMITTER_EMAIL':'fixture@example.invalid','GIT_AUTHOR_DATE':'2000-01-01T00:00:00+0000','GIT_COMMITTER_DATE':'2000-01-01T00:00:00+0000'}
    def git(*a):return subprocess.check_output(['git','-c','core.hooksPath=/dev/null','-c','commit.gpgsign=false',*a],cwd=repo,env=env,stderr=subprocess.DEVNULL)
    def commit(msg):git('add','-A');git('commit','-qm',msg);return git('rev-parse','HEAD').decode().strip()
    git('init','-q','-b','main');(repo/'a.go').write_text('package p\nfunc helper() {}\n');(repo/'copy.go').write_bytes((repo/'a.go').read_bytes());base=commit('initial helper')
    git('checkout','-qb','side');(repo/'odd\nname.go').write_text('package p\nfunc other() {}\n');side=commit('side')
    git('checkout','-q','main');(repo/'a.go').write_text('package p\nfunc caller() {}\n');main=commit('main change')
    git('merge','--no-ff','-qm','merge side','side');head=git('rev-parse','HEAD').decode().strip()
    def manifest():
        commits=[];blobs=set();files=[]
        for line in git('rev-list','--parents','HEAD').decode().splitlines():
            c,*parents=line.split();commits.append((c,parents))
            for record in git('ls-tree','-rz',c).split(b'\0'):
                if not record:continue
                meta,path=record.split(b'\t',1);mode,kind,oid=meta.decode().split();files.append((c,path.decode(),oid));blobs.add(oid)
        # Exercise batch framing, not one subprocess per historical file.
        p=subprocess.run(['git','cat-file','--batch'],cwd=repo,env=env,input=('\n'.join(sorted(blobs))+'\n').encode(),capture_output=True,check=True)
        buf=p.stdout;seen=[]
        while buf:
            header,buf=buf.split(b'\n',1);oid,kind,size=header.split();n=int(size);body=buf[:n];buf=buf[n+1:];seen.append(oid.decode());assert len(body)==n and kind==b'blob'
        assert set(seen)==blobs
        return {'commits':sorted(commits),'files':sorted(files),'blobs':sorted(blobs)}
    a=manifest();check('Git capture repeatable',a==manifest())
    check('merge preserves ordered parents',dict(a['commits'])[head]==[main,side])
    check('NUL paths preserve newline filename',any(p=='odd\nname.go' for _,p,_ in a['files']))
    check('identical historical content deduplicates',len(a['blobs'])<len(a['files']))
    changes=[git('diff-tree','--no-commit-id','--name-only','-r','-z',parent,head).split(b'\0') for parent in [main,side]]
    check('merge changes are parent-relative',changes[0]!=changes[1])
    git('reset','--hard',base);b=manifest();check('rewritten root excludes cached unreachable commits',len(b['commits'])==1 and head not in dict(b['commits']))
    return {'commits_before_reset':len(a['commits']),'unique_blobs':len(a['blobs']),'file_revisions':len(a['files'])}

if __name__=='__main__':
    with tempfile.TemporaryDirectory(prefix='wash-index-model-') as t:
        tmp=pathlib.Path(t);storage_tests(tmp);git_result=git_tests(tmp)
        result={'sqlite_version':sqlite3.sqlite_version,'checks_passed':len(checks),'checks':checks,'git':git_result}
        (ROOT/'results'/'storage-history.json').write_text(json.dumps(result,indent=2));print(json.dumps(result,indent=2))
