#!/usr/bin/env python3
"""Preparation-only tests: synthetic data/stubs, never a product candidate."""
import copy, json, os, pathlib, subprocess, sys, tempfile, unittest
import driver as d

class PreparationTests(unittest.TestCase):
    created_roots=[]
    def setUp(self):
        self.root=pathlib.Path(tempfile.mkdtemp(prefix='codeindex-driver-test-'))
        self.created_roots.append(str(self.root))
        self.rec=d.Recorder(self.root/'evidence',timeout=2);self.rec.root.mkdir()
    def test_command_failure_evidence(self):
        for label,cmd in [('missing',[str(self.root/'absent')]),('nonzero',[sys.executable,'-c','import sys;sys.exit(7)'])]:
            row,folder=self.rec.command(label,cmd)
            self.assertEqual(row['status'],'FAIL');self.assertTrue((folder/'command.json').exists());self.assertTrue((folder/'stderr').exists())
        self.assertIsNone(self.rec.json_command('malformed',[sys.executable,'-c','print("bad-json")']))
        self.rec.timeout=.05
        row,_=self.rec.command('timeout',[sys.executable,'-c','import time;time.sleep(2)'])
        self.assertEqual(row['exit'],124)
    def test_argument_failure_persisted_without_build(self):
        for option in (['--binary',str(self.root/'missing')],['--binary',str(self.root/'missing'),'--binary-sha256','0'*64],[]):
            output=self.root/('run-'+str(len(list(self.root.iterdir()))))
            cmd=[sys.executable,str(d.HERE/'driver.py'),'run','--run-root',str(output),'--module',str(self.root),'--expected-commit','09b9986ce612df3568f0804d983c5e17227e64bf']+option
            r=subprocess.run(cmd,capture_output=True,text=True)
            self.assertEqual(r.returncode,1);report=json.loads((output/'report.json').read_text());self.assertEqual(report['status'],'FAIL');self.assertFalse((output/'build-module').exists())
    def test_content_preflight_detects_stat_cache_false_clean(self):
        source=self.root/'source';source.mkdir();(source/'a.py').write_text('x=10\n')
        subprocess.run(['git','init','-q','-b','main',str(source)],check=True)
        subprocess.run(['git','-C',str(source),'add','.'],check=True)
        subprocess.run(['git','-C',str(source),'-c','user.name=QA','-c','user.email=qa@example.invalid','-c','commit.gpgSign=false','commit','-qm','seed'],check=True)
        commit=d.git(source,'rev-parse','HEAD').decode().strip();tree=d.git(source,'rev-parse','HEAD^{tree}').decode().strip()
        self.assertEqual(len(d.pinned_inventory(source,commit,tree)),1)
        subprocess.run(['git','-C',str(source),'update-index','--assume-unchanged','a.py'],check=True)
        stat=(source/'a.py').stat();(source/'a.py').write_text('x=11\n');os.utime(source/'a.py',ns=(stat.st_atime_ns,stat.st_mtime_ns))
        self.assertEqual(d.git(source,'status','--porcelain'),b'')
        with self.assertRaisesRegex(ValueError,'Working bytes differ'):d.pinned_inventory(source,commit,tree)
    def test_declared_crlf_is_recorded_without_hiding_edits(self):
        source=self.root/'eol-source';source.mkdir();(source/'.gitattributes').write_text('*.bat text eol=crlf\n');(source/'a.bat').write_bytes(b'echo hello\n')
        subprocess.run(['git','init','-q','-b','main',str(source)],check=True)
        subprocess.run(['git','-C',str(source),'add','.'],check=True,capture_output=True)
        subprocess.run(['git','-C',str(source),'-c','user.name=QA','-c','user.email=qa@example.invalid','-c','commit.gpgSign=false','commit','-qm','seed'],check=True)
        commit=d.git(source,'rev-parse','HEAD').decode().strip();tree=d.git(source,'rev-parse','HEAD^{tree}').decode().strip()
        (source/'a.bat').write_bytes(b'echo hello\r\n')
        inventory=d.pinned_inventory(source,commit,tree)
        self.assertEqual(inventory['a.bat']['checkout_transform'],'declared_crlf')
        self.assertEqual(inventory['a.bat']['content'],d.sha(b'echo hello\r\n'))
        subprocess.run(['git','-C',str(source),'update-index','--assume-unchanged','a.bat'],check=True)
        (source/'a.bat').write_bytes(b'echo WRONG\r\n')
        with self.assertRaises(ValueError):d.pinned_inventory(source,commit,tree)
    def fixture(self):
        source=self.root/'src';source.mkdir();data=b'def value():\n    return 10\n';(source/'alpha.py').write_bytes(data)
        inventory={'alpha.py':{'content':d.sha(data),'size':len(data),'kind':'regular','mode':'100644'}}
        root={'id':'root-test','host':'local','absolute_path':str(source)}
        coverage=[dict(language='python',files=1,bytes=len(data),indexed=1,text_only=0,unsupported=0,binary=0,skipped=0,errors=0,parsed=1,parse_errors=0)]
        meta={'root':root,'revision':'rev-test','coverage':coverage,'diagnostics':[]}
        file={'id':'file','path':'alpha.py','kind':'regular','content':d.sha(data),'size':len(data),'language':'python','disposition':'indexed'}
        facts={'file':file,'capabilities':{},'diagnostics':[],'definitions':[]}
        export={'revision':'rev-test','manifest':{'files':[file]},'files':[facts],'resolution':{},'history':{}}
        span={'start':{'byte':0,'line':0,'column':0},'end':{'byte':len(data),'line':2,'column':0}}
        inspect={**meta,'location':{'path':'alpha.py','content':d.sha(data)},'excerpt':data.decode(),'excerpt_range':span,'truncated':False}
        return source,data,inventory,meta,export,inspect
    def test_coverage_dispositions_and_rejections(self):
        source,data,inventory,meta,export,inspect=self.fixture()
        result=d.reconcile(export,inventory,[],meta['coverage']);self.assertEqual(result['tracked_files'],1)
        bad=copy.deepcopy(export);bad['files'][0]['file']['content']='wrong'
        with self.assertRaises(ValueError):d.reconcile(bad,inventory,[],meta['coverage'])
        for path,lang in [('shell.ex','elixir'),('test.exs','elixir'),('group.erl','erlang'),('fixtures/node_modules/pkg/index.js','javascript')]:
            e=copy.deepcopy(export);e['files'][0]['file'].update(path=path,language=lang,disposition='unsupported',reason='synthetic unsupported parser');e['manifest']['files']=[e['files'][0]['file']]
            c=[dict(meta['coverage'][0],language=lang,indexed=0,unsupported=1,parsed=0)]
            self.assertEqual(d.reconcile(e,{path:inventory['alpha.py']},['node_modules/**'],c)['per_language'][lang]['unsupported'],1)
        bad=copy.deepcopy(export);bad['files'][0]['diagnostics']=[{'code':'parse_error'}]
        with self.assertRaisesRegex(ValueError,'Coverage mismatch'):d.reconcile(bad,inventory,[],meta['coverage'])
    def test_meta_and_exact_inspect_bytes(self):
        source,data,inventory,meta,export,inspect=self.fixture()
        with self.assertRaises(ValueError):d.meta(meta,source,'wrong-revision')
        with self.assertRaises(ValueError):d.meta(meta,source/'wrong')
        class Stub:
            def query(self,*args):return inspect
        d.inspect_evidence(Stub(),source,None,'file','rev-test',inventory)
        inspect['excerpt']='wrong'
        with self.assertRaisesRegex(ValueError,'differs'):d.inspect_evidence(Stub(),source,None,'file','rev-test',inventory)
    def test_full_stub_query_refresh_gc_path_reports_scoped_checks(self):
        source,data,inventory,meta,export,inspect=self.fixture()
        responses={'export':export,'scan':dict(meta,discovered=1,read=1,reused=1,deleted=0),'status':dict(meta,indexed=True),'overview':dict(meta,components=[{'id':'component','files':['file'],'evidence':['file']}],entry_points=[],truncated=False),'inspect':inspect,'search':dict(meta,hits=[{'id':'chunk','location':{'path':'alpha.py'}}],truncated=False)}
        payload=self.root/'responses.json';payload.write_text(json.dumps(responses))
        stub=self.root/'stub'
        stub.write_text('#!'+sys.executable+'\nimport json,sys\nr=json.load(open('+repr(str(payload))+'))\nop=sys.argv[1]\nq=json.load(sys.stdin) if "--request" in sys.argv else {}\nx=r.get(op,r["export"])\nif op=="inspect" and q.get("id")=="component": x={**r["status"],"component":{"id":"component"}}\nprint(json.dumps(x))\n');stub.chmod(0o755)
        candidate=d.Candidate(self.rec,stub,stub)
        p={'id':'synthetic','commit':'a'*40,'exclude_patterns':[]}
        cases=[{'id':'synthetic-seed','project':'synthetic','evidence':[{'commit':'a'*40,'path':'alpha.py','anchor':'def value():','line_start':1,'file_sha256':d.sha(data)}]}]
        result=d.corpus_project(candidate,p,source,self.root/'indexes/index.sqlite',inventory,cases)
        self.assertEqual(result['status'],'PASS');self.assertEqual(result['seeds'][0]['status'],'PASS');self.assertIn('No semantic gold scoring',result['limits'])
        self.assertTrue(all(c['status']!='FAIL' for c in self.rec.checks))
        self.assertGreater(len(list((self.rec.root/'commands').iterdir())),10)
    def test_scenario_artifact_mismatch_saves_failure(self):
        index=self.root/'scenario/indexes';root=self.root/'scenario/primary';root.mkdir(parents=True)
        config=self.root/'candidate.json';config.write_text(json.dumps({'binary':str(sys.executable),'binary_sha256':'0'*64}))
        request={'index_root':str(index),'checkpoint':{'id':'before'},'live_roots':{'primary':str(root)}}
        result=subprocess.run([sys.executable,str(d.HERE/'scenario_adapter.py')],input=json.dumps(request),capture_output=True,text=True,env={**os.environ,'CODEINDEX_QA_CONFIG':str(config)})
        self.assertEqual(json.loads(result.stdout)['status'],'FAIL')
        self.assertTrue((index/'qa/before/adapter-failure.json').exists())
    def test_module_archive_is_not_empty_from_subdirectory(self):
        repo=self.root/'repo';module=repo/'module';module.mkdir(parents=True)
        (module/'go.mod').write_text('module example.invalid/fixture\n\ngo 1.26\n')
        subprocess.run(['git','init','-q','-b','main',str(repo)],check=True)
        subprocess.run(['git','-C',str(repo),'add','.'],check=True)
        subprocess.run(['git','-C',str(repo),'-c','user.name=QA','-c','user.email=qa@example.invalid','-c','commit.gpgSign=false','commit','-qm','seed'],check=True)
        commit=d.git(repo,'rev-parse','HEAD').decode().strip()
        class StubBuild(d.Recorder):
            def command(self,label,argv,request=None,cwd=None):
                if str(argv[0])=='go':
                    if '-o' in argv:pathlib.Path(argv[argv.index('-o')+1]).write_bytes(b'stub build only')
                    return {'exit':0},self.root
                return super().command(label,argv,request,cwd)
        recorder=StubBuild(self.rec.root)
        info=d.provenance(recorder,module,commit)
        self.assertEqual((recorder.root/'build-module/go.mod').read_bytes(),(module/'go.mod').read_bytes())
        self.assertEqual(info['source_commit'],commit)
    def test_existing_run_root_refused(self):
        with self.assertRaises(ValueError):d.clean_output(self.root)

if __name__=='__main__':
    program=unittest.main(verbosity=2,exit=False)
    if os.environ.get('QA_TEST_REPORT'):
        d.save(pathlib.Path(os.environ['QA_TEST_REPORT']),{'scope':'preparation-only stubs/synthetic sources; no product indexed','tests':program.result.testsRun,'failures':len(program.result.failures),'errors':len(program.result.errors),'scratch_roots':PreparationTests.created_roots})
    sys.exit(0 if program.result.wasSuccessful() else 1)
