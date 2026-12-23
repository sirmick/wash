#!/usr/bin/env python3
"""Final exact supplied tests, independent ambiguity and read-only MCP nonmutation."""
import argparse,json,pathlib,sys
from driver import Candidate,Recorder,QA,sha,save,require,git
from supplement import MCP

def main():
    ap=argparse.ArgumentParser();ap.add_argument('--base',type=pathlib.Path,required=True);ap.add_argument('--module',type=pathlib.Path,required=True);ap.add_argument('--label',default='extra-gates');a=ap.parse_args()
    require('/' not in a.label and a.label not in ('.','..'),'Safe label required');output=a.base/a.label;require(not output.exists(),'Extra gates already exist');output.mkdir();rec=Recorder(output,600)
    cfg=json.loads((a.base/'candidate.json').read_text());require(git(a.module,'rev-parse','HEAD').decode().strip()==cfg['source_commit'],'Wrong exact test checkout')
    require(not git(a.module,'status','--porcelain'),'Test checkout dirty')
    for key in ('binary','helper'):require(sha(pathlib.Path(cfg[key]).read_bytes())==cfg[key+'_sha256'],'Artifact mismatch')
    tests,tests_dir=rec.command('supplied-engine-extraction-tests',['go','test','-count=1','-v','./engine','./extract'],cwd=a.module)
    require(tests['exit']==0,'Supplied exact engine/extract tests failed')
    ambiguity=output/'same-module';result,ambiguity_command=rec.command('independent-ambiguity',[sys.executable,str(QA/'integration/ambiguity_check.py'),'--base',str(a.base),'--output',str(ambiguity)])
    require(result['exit']==0,'Independent ambiguity/edit/delete failed')
    candidate=Candidate(rec,cfg['binary'],cfg['helper']);root=ambiguity/'source';index=ambiguity/'index.sqlite';before=candidate.export(root,index)
    file=next(f['file'] for f in before['files'] if f['file']['path']=='main.go')
    mcp=MCP(cfg['binary'],root,index,output/'read-only-mcp',read_only=True)
    try:
        tools=mcp.request('tools/list',{})['tools'];names={t['name'] for t in tools}
        require('source_scan' not in names and 'source_open' not in names and len(names)==6,'Read-only surface exposes mutation tools')
        for op,request in [('status',{}),('overview',{'limit':100}),('search',{'text':'Caller','limit':100}),('inspect',{'id':file['id']}),('history',{'enrich':False,'limit':100})]:
            error,value=mcp.tool(op,request);require(not error,'Read-only query failed')
        error,rejected=mcp.tool('history',{'enrich':True,'mode':'replace','max_commits':1})
        require(error,'Read-only history enrichment unexpectedly succeeded')
    finally:mcp.close()
    require(candidate.export(root,index)==before,'Read-only requests changed complete persisted Export')
    report={'status':'PASS','product':cfg['source_commit'],'driver':git(QA,'rev-parse','HEAD').decode().strip(),'supplied_tests':str(tests_dir),'independent_ambiguity_report':str(ambiguity/'report.json'),'read_only_mcp_transcript':str(output/'read-only-mcp/transcript.json'),'read_only_export_unchanged':True,'rejected_history_enrichment':rejected,'scope':'Supplied private-hook cancellation/rollback tests; independent candidate-state invalidation and real read-only subprocess nonmutation. No invented public fault API.'}
    save(output/'report.json',report);print('final extra gates PASS')
if __name__=='__main__':main()
