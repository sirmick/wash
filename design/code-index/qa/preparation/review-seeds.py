#!/usr/bin/env python3
"""Capture independently selected review witnesses; does not promote draft gold."""
import hashlib,json,pathlib,subprocess
HERE=pathlib.Path(__file__).resolve().parent
roots=json.loads((HERE/'roots.json').read_text())
cases=[json.loads(x) for x in (HERE.parent/'cases.seed.jsonl').read_text().splitlines()]
# Witnesses supplement (not replace) the frozen evidence pack. All were inspected.
reviews=[
('wash-mcp-reviewer','PASS','Merge and reviewer filtering supported; extend launch anchor to include ACP conversion and separate injection. Test is ordinary session only.', [('internal/agentpolicy/agentpolicy.go',430,434),('apps/agentd/be/adapters.go',401,406),('apps/agentd/be/adapters.go',432,439)]),
('wash-protocol-authority','PASS','Source authority and regeneration supported; original Makefile span ends before drift-check implementation.', [('Makefile',215,233),('web/lib/src/agent-protocol.gen.ts',1,6)]),
('redoubt-ipc-pages','PASS','Call outcome ownership is independent of status; send transfers on receipt. API/source review only, no kernel execution.', [('docs/kernel/ipc.md',34,51),('libs/rt/src/ipc.rs',206,247),('libs/sys/src/call.rs',324,326)]),
('redoubt-built-vs-planned','PASS','Status lines support the claims. Host-only partial editor testing is a documented claim, not a new observed test result.', [('docs/README.md',28,56),('docs/userland/shell.md',947,961),('docs/userland/shell.md',1050,1056)]),
('flask-request-dispatch','PASS','Behavior supported. Finding: frozen test anchor is ordinary request processing; use the adjacent early-return test for the actual claim.', [('src/flask/app.py',1045,1054),('tests/test_basic.py',736,760)]),
('flask-setup-after-request','PASS','Guard and multiworker rationale supported; guard does not detect every possible setup mutation.', [('src/flask/sansio/app.py',411,421),('src/flask/sansio/scaffold.py',43,49),('tests/test_basic.py',1707,1719),('docs/lifecycle.rst',36,51)]),
('ripgrep-ignore-filters','PASS','Independent controls supported. Finding: original GUIDE anchor is table of contents, not filtering contract.', [('crates/ignore/src/walk.rs',888,902),('GUIDE.md',173,200)]),
('ripgrep-config-precedence','PASS','Configuration prepended and no-config bypass supported; do not generalize all option semantics as last value wins.', [('crates/core/flags/config.rs',15,31),('crates/core/flags/parse.rs',87,108)]),
('curl-write-callback','PASS','Short write error and special pause branch supported. Qualification: nonnetwork/file protocol rejects pause; no unconditional promise of successful pause.', [('docs/libcurl/opts/CURLOPT_WRITEFUNCTION.md',35,68),('lib/cw-out.c',197,219)]),
('curl-multi-not-blocking','PASS','Documented progress/completion flow supported; public source anchor delegates to internal multi_perform. No transfer timing measured.', [('docs/libcurl/curl_multi_perform.md',35,62),('lib/multi.c',3035,3045)]),
('fmt-runtime-format','PASS','Runtime wrapper lives in core.h at this pin; runtime checking explicitly documented and unmatched brace test asserts exception.', [('include/fmt/core.h',2720,2730),('test/format-test.cc',621,628)]),
('fmt-custom-formatter','PASS','Both extension mechanisms supported. Add qualification: same-namespace format_as; overlapping formatter specialization can be ambiguous.', [('doc/api.md',87,99),('doc/api.md',119,125),('include/fmt/format.h',4397,4406)]),
('vite-env-exposure','PASS','Default prefix, filtering, process precedence and empty-prefix rejection supported. Original loadEnv span omits filtering/precedence.', [('packages/vite/src/node/env.ts',33,37),('packages/vite/src/node/env.ts',80,103),('packages/vite/src/node/env.ts',109,117)]),
('vite-plugin-order','PASS','Grouping supported; hook-order qualification lies two lines beyond original doc span.', [('docs/guide/api-plugin.md',627,639),('packages/vite/src/node/config.ts',2409,2425)]),
('prometheus-rate-reset','PASS','Delegation true,true and documented reset/extrapolation supported. Do not claim uniform algorithm: anchored/smoothed selectors branch to extended helpers.', [('promql/functions.go',1226,1229),('promql/functions.go',819,839),('docs/querying/functions.md',818,824)]),
('prometheus-wal-fragmentation','PASS','Docs and log writer support page fragmentation and segment boundary rule. Original repair test anchor is weak evidence for oversized records; no oversized-record test executed.', [('tsdb/wlog/wlog.go',40,45),('tsdb/wlog/wlog.go',704,736),('tsdb/docs/format/wal.md',18,23)]),
('wash-history-html-preview','PASS','Parent-relative addition and integration/test changes verified from Git diff; tests inspected only.', [('apps/edit/fe/src/html-preview.ts',1,17),('e2e/tests/edit-html-preview.spec.ts',17,47)]),
('redoubt-history-interrupt','PASS','Exact historical commit adds queued-input discard and driver/bench tests. Original test anchor is module declaration. Later console reads remain new input; machine mode has a separate rule.', [('userland/shell/lib/redoubt/shell/driver.ex',41,47),('userland/shell/test/redoubt/shell/driver_test.exs',351,390)])]
out=[]
for c,(id,status,note,spans) in zip(cases,reviews,strict=True):
 assert c['id']==id
 rev=c['history_window']['after'] if c['history_window'] else c['commit']
 def git(*args):return subprocess.check_output(['git','-C',roots[c['project']],*args])
 witnesses=[]
 for path,start,end in spans:
  data=git('show',rev+':'+path);lines=data.decode().splitlines();assert end<=len(lines)
  witnesses.append(dict(commit=rev,path=path,line_start=start,line_end=end,file_sha256=hashlib.sha256(data).hexdigest(),span_sha256=hashlib.sha256(('\n'.join(lines[start-1:end])+'\n').encode()).hexdigest()))
 row=dict(id=id,project=c['project'],commit=rev,status=status,scope='manual source/document consistency review, not executable product acceptance',finding=note,witnesses=witnesses,tests_executed=False)
 if c['history_window']:
  h=c['history_window'];git('merge-base','--is-ancestor',h['after'],c['commit'])
  row['history']={**h,'reachable_from_pin':True,'parents':git('rev-list','--parents','-n','1',rev).decode().split()[1:],'name_status':git('diff','--name-status',h['before'],h['after']).decode().splitlines()}
 out.append(row)
(HERE/'seed-review.json').write_text(json.dumps(out,indent=2)+'\n')
print('Captured 18 source reviews; no gold mutation; no corpus tests executed.')
