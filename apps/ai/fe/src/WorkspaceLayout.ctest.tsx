import type { agentproto } from '@wash/ui';
import { afterEach, expect, test, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';

import { WorkspaceLayout } from './WorkspaceLayout';

// jsdom has no scrolling implementation; the transcript uses this browser API.
HTMLElement.prototype.scrollTo = vi.fn();
afterEach(cleanup);
// Fixtures fill the fields a test does not care about, so each literal says
// only what it is testing.
const member = (o: Partial<agentproto.Member> & { id: string; name: string }): agentproto.Member =>
 ({ provider: 'codex', cwd: '/project', session_id: '', creator: '', lifetime: 'resident', state: 'available', can_spawn: false, ...o });
const message = (o: Partial<agentproto.Message> & { id: string }): agentproto.Message =>
 ({ swarm_id: 'w', sender: '', recipient: '', type: 'progress', body: '', delivery: 'queued', created_at: 0, ...o });
const thread = (o: Partial<agentproto.QAThread> & { id: string }): agentproto.QAThread =>
 ({ node: '', title: '', assignee: '', creator: '', state: 'open', blocking: false, revision: 1, decision_refs: [], events: [], ...o });
const workspace = (o: Partial<agentproto.Workspace> & { id: string; name: string }): agentproto.Workspace =>
 ({ qa: [], project_root: '/project', orchestrator: '', state: 'active', revision: 1, plan_revision: 1,
    max_active: 4, max_members: 16, plan: [], members: [], assignments: [], messages: [], ...o });
const noWorkspace: agentproto.WorkspaceState = { kind: 'workspace_state', key: '', sequence: 0, workspace: null };
const frame = (): agentproto.WorkspaceState => ({kind:'workspace_state', key:'acp:1', sequence:1, workspace: workspace({
 id:'w', name:'Timer team', state:'active',revision:1,orchestrator:'lead',
 plan:[{id:'M1',title:'Build',template:'milestone',state:'active',revision:1},{id:'timer',title:'Build timer',parent:'M1',state:'active',revision:1,body:'Use a monotonic clock.'}],
 members:[member({id:'lead',name:'Architect',session_id:'s',provider:'codex',lifetime:'resident',state:'available',emoji:'🔎',status:'Reviewing'})],
 assignments:[],messages:[],
}),activity:{lead:'working'}});

test('the Plan tab and member inspection preserve the conversation and send distinct human actions', async () => {
 const onAction=vi.fn(); render(() => <WorkspaceLayout frame={frame()} onAction={onAction}>Conversation</WorkspaceLayout>);
 expect(screen.getByRole('tab',{name:'Plan'})).toBeTruthy();
 await fireEvent.click(screen.getByTestId('workspace-plan-link'));
 expect(screen.getByTestId('workspace-plan-state-timer').textContent).toBe('active');
 await fireEvent.click(screen.getByTestId('workspace-plan-node-timer'));
 expect(screen.getByTestId('workspace-plan-detail').textContent).toContain('monotonic');
 await fireEvent.click(screen.getByTestId('workspace-member-lead'));
 expect(onAction).toHaveBeenCalledWith('member_inspect',{member_id:'lead'});
 expect(onAction).not.toHaveBeenCalledWith('member_open',expect.anything());
 const input=screen.getByLabelText('Message Architect');
 await fireEvent.input(input,{target:{value:'Check the clock'}});
 await fireEvent.click(screen.getByText('Send message'));
 expect(onAction).toHaveBeenCalledWith('member_message',{recipient:'lead',body:'Check the clock'});
});

test('the plan updates live while selection and a human draft survive', async () => {
 const [value,setValue]=createSignal(frame());
 render(() => <WorkspaceLayout frame={value()} onAction={()=>{}}>Conversation</WorkspaceLayout>);
 await fireEvent.click(screen.getByTestId('workspace-member-lead'));
 await fireEvent.input(screen.getByLabelText('Message Architect'),{target:{value:'Unsaved feedback'}});
 setValue({...value(),workspace:{...value().workspace!,revision:2,plan:value().workspace!.plan!.map((n)=>n.id==='timer'?{...n,state:'done',revision:2}:n)}});
 expect((screen.getByLabelText('Message Architect') as HTMLTextAreaElement).value).toBe('Unsaved feedback');
 await fireEvent.click(screen.getByRole('tab', {name:'Plan'}));
 // Done, the node folds into its level's chip until done work is shown.
 expect(screen.getByTestId('workspace-plan-done-M1/0/done').textContent).toContain('1 done');
 await fireEvent.click(screen.getByTestId('workspace-plan-show-done'));
 expect(screen.getByTestId('workspace-plan-state-timer').textContent).toBe('done');
 localStorage.removeItem('wash.agent.plan.showDone');
 await fireEvent.click(screen.getByRole('tab', {name:/Architect/}));
 expect((screen.getByLabelText('Message Architect') as HTMLTextAreaElement).value).toBe('Unsaved feedback');
});

// A member on a node shows it on the graph, live, and the graph opens its
// tab; the tab's breadcrumb leads back to the node.
test('the graph navigates to a member and the breadcrumb back to its node', async () => {
 const f=frame();
 f.workspace!.members!.push(member({id:'impl',name:'Implementer',node:'timer',session_id:'s2',state:'available'}));
 f.activity={...f.activity,impl:'needs-input'};
 const onAction=vi.fn();
 render(() => <WorkspaceLayout frame={f} onAction={onAction}>Conversation</WorkspaceLayout>);
 await fireEvent.click(screen.getByRole('tab',{name:'Plan'}));
 expect(screen.getByTestId('workspace-plan-needs-you-timer')).toBeTruthy();
 expect(screen.getByTestId('workspace-plan-member-impl').textContent).toContain('Needs you');
 await fireEvent.click(screen.getByTestId('workspace-plan-member-impl'));
 expect(onAction).toHaveBeenLastCalledWith('member_inspect',{member_id:'impl'});
 const crumb=screen.getByTestId('workspace-member-breadcrumb');
 expect(crumb.textContent).toContain('M1');
 expect(crumb.textContent).toContain('timer');
 await fireEvent.click(screen.getByRole('button',{name:/timer/}));
 expect(screen.getByRole('tab',{name:'Plan'}).getAttribute('aria-selected')).toBe('true');
 expect(screen.getByTestId('workspace-plan-node-timer').getAttribute('data-selected')).toBe('true');
});

const question = (o: Partial<agentproto.PendingQuestion> & { id: string }): agentproto.PendingQuestion =>
 ({ row_key: '', source: 'decision', age_ms: 0, set: { questions: [{ id: 'q1', question: 'Ship?', options: [{ label: 'Yes' }, { label: 'No' }], recommended: 'Yes' }] }, ...o });

// A question is answered in the asker's tab, pinned above its turns; the
// sidebar lists it as the way there, and the tab carries a dot.
test('a member question is answered in its tab, and paused members have a resume control', async () => {
 const f=frame();f.workspace!.members![0].state='paused';f.questions=[question({id:'d1',member_id:'lead'})];
 const onAction=vi.fn(), onQuestionAnswer=vi.fn();
 render(()=> <WorkspaceLayout frame={f} onAction={onAction} onQuestionAnswer={onQuestionAnswer}>Conversation</WorkspaceLayout>);
 await fireEvent.click(screen.getByTestId('workspace-question-for-d1'));
 expect(screen.getByRole('tab',{name:/Architect ●/}).getAttribute('aria-selected')).toBe('true');
 await fireEvent.click(screen.getByTestId('question-option-q1-1'));
 await fireEvent.click(screen.getByTestId('question-submit-d1'));
 expect(onQuestionAnswer).toHaveBeenCalledWith('d1','accept',{q1:{selected:['No']}});
 await fireEvent.click(screen.getByText('Resume member'));
 expect(onAction).toHaveBeenCalledWith('member_resume',{member_id:'lead'});
});


test('live activity and usage update independently of the plan and retain unknown counts', async () => {
 const [value,setValue]=createSignal(frame());
 render(() => <WorkspaceLayout frame={value()} onAction={()=>{}}>Conversation</WorkspaceLayout>);
 const dot=screen.getByTestId('workspace-activity-lead');
 expect(screen.getByTestId('workspace-usage-lead').textContent).toContain('not reported');
 setValue({...value(),activity:{lead:'thinking'},usage:{lead:{used:14689,size:258400}}});
 expect(dot.getAttribute('data-activity')).toBe('thinking');
 expect(dot.getAttribute('data-pulse')).toBe('true');
 expect(screen.getByTestId('workspace-usage-lead').textContent).toContain('14,689 / 258,400 tokens');
 setValue({...value(),activity:{lead:'tool'},activity_detail:{lead:'Running tests'}});
 expect(screen.getByText('Running tests')).toBeTruthy();
 expect(screen.getByTestId('workspace-activity-label-lead').textContent).toBe('Using tools');
 setValue({...value(),activity:{lead:'waiting-message'}});
 expect(dot.getAttribute('data-pulse')).toBe('false');
 expect(screen.queryByText('Running tests')).toBeNull();
 expect(screen.getByTestId('workspace-activity-label-lead').textContent).toBe('Awaiting message');
});

test('tabs deduplicate, keep conversation mounted and reset only when the workspace changes', async () => {
 const [value,setValue]=createSignal<agentproto.WorkspaceState>(noWorkspace);
 const onAction=vi.fn();
 render(() => <WorkspaceLayout frame={value()} currentSessionID="own" onAction={onAction}><textarea aria-label="Conversation draft"/></WorkspaceLayout>);
 const input=screen.getByLabelText('Conversation draft') as HTMLTextAreaElement;
 await fireEvent.input(input,{target:{value:'Keep my work'}});
 expect(screen.queryByRole('tablist')).toBeNull();
 const f=frame();f.workspace!.members!.push(member({id:'owner',name:'Orchestrator',session_id:'own',provider:'codex',lifetime:'resident',state:'available'}));
 setValue(f);
 expect(onAction).toHaveBeenLastCalledWith('member_inspect',{member_id:''});
 await fireEvent.click(screen.getByTestId('workspace-member-lead'));
 await fireEvent.click(screen.getByTestId('workspace-member-lead'));
 // Conversation, the Plan tab beside it, and the member once.
 expect(screen.getAllByRole('tab')).toHaveLength(3);
 expect(screen.getByTestId('workspace-sidebar').querySelector('[data-testid="workspace-member-detail"]')).toBeNull();
 expect(screen.getByTestId('workspace-main').contains(screen.getByTestId('workspace-member-detail'))).toBe(true);
 expect(screen.queryByTestId('agent-composer')).toBeNull();
 await fireEvent.input(screen.getByLabelText('Message Architect'),{target:{value:'Member draft'}});
 await fireEvent.click(screen.getByTestId('workspace-plan-link'));
 expect(onAction).toHaveBeenLastCalledWith('member_inspect',{member_id:''});
 expect(screen.getByTestId('workspace-sidebar').querySelector('[data-testid="workspace-plan"]')).toBeNull();
 await fireEvent.keyDown(screen.getByRole('tab',{name:/Plan/}),{key:'ArrowRight'});
 expect(screen.getByRole('tab',{name:/Architect/}).getAttribute('aria-selected')).toBe('true');
 expect((screen.getByLabelText('Message Architect') as HTMLTextAreaElement).value).toBe('Member draft');
 await fireEvent.click(screen.getByTestId('workspace-member-owner'));
 expect(screen.getByRole('tab',{name:'Conversation'}).getAttribute('aria-selected')).toBe('true');
 expect(screen.getByLabelText('Conversation draft')).toBe(input);
 expect(input.value).toBe('Keep my work');
 await fireEvent.click(screen.getByTestId('workspace-close-lead'));
 expect(screen.queryByRole('tab',{name:/Architect/})).toBeNull();
 await fireEvent.click(screen.getByTestId('workspace-member-lead'));
 setValue(noWorkspace);
 expect(screen.queryByRole('tablist')).toBeNull();
 expect(screen.queryByTestId('workspace-sidebar')).toBeNull();
 expect(screen.getByLabelText('Conversation draft')).toBe(input);
 expect(input.value).toBe('Keep my work');
 setValue({...f,workspace:{...f.workspace!,id:'another'}});
 expect(screen.getAllByRole('tab')).toHaveLength(2);
 await fireEvent.click(screen.getByTestId('workspace-member-lead'));
 expect((screen.getByLabelText('Message Architect') as HTMLTextAreaElement).value).toBe('');
 setValue({...value(),workspace:{...value().workspace!,members:[]}});
 expect(screen.getByRole('tab',{name:'Conversation'}).getAttribute('aria-selected')).toBe('true');
});

test('sidebar width is keyboard resizable, bounded and remembered', async () => {
 localStorage.removeItem('wash.agent.workspace.split');
 const mounted=render(() => <WorkspaceLayout frame={frame()} onAction={()=>{}}>Conversation</WorkspaceLayout>);
 const divider=screen.getByRole('separator');
 await fireEvent.keyDown(divider,{key:'ArrowLeft'});
 expect(divider.getAttribute('aria-valuenow')).toBe('68');
 await fireEvent.keyDown(divider,{key:'Home'});
 await fireEvent.keyDown(divider,{key:'ArrowLeft'});
 expect(divider.getAttribute('aria-valuenow')).toBe('35');
 await fireEvent.keyDown(divider,{key:'End'});
 expect(divider.getAttribute('aria-valuenow')).toBe('85');
 mounted.unmount();
 render(() => <WorkspaceLayout frame={frame()} onAction={()=>{}}>Conversation</WorkspaceLayout>);
 expect(screen.getByRole('separator').getAttribute('aria-valuenow')).toBe('85');
 localStorage.removeItem('wash.agent.workspace.split');
});

test('QA opens in the main panel, refreshes live and approval controls address the selected teammate', async () => {
 const f=frame();f.workspace!.qa=[thread({id:'q1',node:'K5',title:'Wakeup bound',assignee:'lead',state:'open',blocking:true,revision:1})];f.qa_markdown='# Workspace QA\n\n## K5 · q1 — Wakeup bound\n\nAwaiting architect.';
 f.workspace!.qa_dir='/data/project/.wash/qa';
 f.preview={member_id:'lead',events:[],asks:[{id:'approval-1',agent:'claude',row_key:'acp:1',tool:'Read',subject:'workspace_get',age_ms:0}]};
 const [value,setValue]=createSignal(f);const onAction=vi.fn(),onAnswer=vi.fn();
 render(() => <WorkspaceLayout frame={value()} onAction={onAction} onAnswer={onAnswer}>Conversation</WorkspaceLayout>);
 await fireEvent.click(screen.getByTestId('workspace-question-q1'));
 expect(screen.getByRole('tab',{name:/Questions/}).getAttribute('aria-selected')).toBe('true');
 expect(screen.getByTestId('workspace-qa').textContent).toContain('Awaiting architect');
 expect(screen.getByTestId('workspace-qa-path').textContent).toBe('/data/project/.wash/qa');
 setValue({...value(),qa_document_status:{path:'',state:'error',error:'disk full'}});
 expect(screen.getByRole('alert').textContent).toContain('disk full');
 setValue({...value(),qa_document_status:{path:'',state:'saved'}});
 expect(screen.queryByRole('alert')).toBeNull();
 expect(screen.getByTestId('workspace-sidebar').querySelector('[data-testid="workspace-qa"]')).toBeNull();
 setValue({...value(),qa_markdown:'# Workspace QA\n\nOwner chose bound A.'});
 expect(screen.getByTestId('workspace-qa').textContent).toContain('Owner chose bound A');
 expect(onAction).not.toHaveBeenCalledWith('member_inspect',{member_id:'qa'});
 await fireEvent.click(screen.getByTestId('workspace-member-lead'));
 expect(screen.getByText('workspace_get')).toBeTruthy();
 const allow=screen.getByText('Allow');
 await fireEvent.click(allow);
 expect(onAnswer).toHaveBeenCalledWith('approval-1','allow');
});

test('attention shows unselected teammate approvals, owner decisions and save failures before the plan', async () => {
 const f=frame();f.approvals=[{id:'pending',member_id:'lead',tool:'Read',subject:'notes'}];
 f.workspace!.messages=[message({id:'decision',sender:'lead',recipient:'human',type:'decision_request',body:'Choose?',delivery:'recorded'})];
 f.questions=[question({id:'decision',member_id:'lead',set:{questions:[{id:'q1',question:'Choose?'}]}})];
 f.qa_document_status={path:'',state:'error',error:'disk full'};
 const [value,setValue]=createSignal(f);const onAction=vi.fn();
 render(()=><WorkspaceLayout frame={value()} onAction={onAction}>Conversation</WorkspaceLayout>);
 const attention=screen.getByTestId('workspace-attention');
 expect(attention.compareDocumentPosition(screen.getByTestId('workspace-plan-link')) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
 expect(attention.textContent).toContain('Approval needed');expect(attention.textContent).toContain('Choose?');expect(attention.textContent).toContain('disk full');
 await fireEvent.click(screen.getByTestId('workspace-approval-pending'));
 expect(onAction).toHaveBeenLastCalledWith('member_inspect',{member_id:'lead'});
 await fireEvent.click(screen.getByTestId('workspace-qa-save-error'));
 expect(screen.getByRole('tab',{name:/Questions/}).getAttribute('aria-selected')).toBe('true');
 setValue({...value(),approvals:[],questions:[],qa_document_status:{path:'',state:'saved'},workspace:{...value().workspace!,messages:[]}});
 expect(screen.queryByTestId('workspace-attention')).toBeNull();
});

// Two levels instead of bare codes: members group under their node's title,
// members on no node first, and a role-only name gets its node on the tab.
test('the team groups members under their plan nodes', async () => {
 const f = frame();
 f.workspace!.plan!.push({id:'CT1',title:'Console input-flood test',state:'active',revision:1});
 f.workspace!.members!.push(
  member({id:'ct1-impl',name:'Implementer',node:'CT1',role:'implementer',session_id:'s2',provider:'claude',lifetime:'resident',state:'available'}),
  member({id:'g1-red',name:'Red team',node:'G1',role:'reviewer',session_id:'s3',provider:'claude',lifetime:'resident',state:'available'}));
 f.workspace!.qa = [thread({id:'q',node:'CT1',title:'Flake budget?',assignee:'lead',state:'open',blocking:false,revision:1})];
 render(() => <WorkspaceLayout frame={f} onAction={vi.fn()}>Conversation</WorkspaceLayout>);
 const sections = [...screen.getByTestId('workspace-sidebar').querySelectorAll('section[data-testid^="workspace-team-"]')].map(s => s.getAttribute('data-testid'));
 expect(sections).toEqual(['workspace-team-coordination', 'workspace-team-CT1', 'workspace-team-G1']);
 expect(screen.getByTestId('workspace-team-CT1').textContent).toContain('CT1 · Console input-flood test');
 expect(screen.getByTestId('workspace-team-CT1').contains(screen.getByTestId('workspace-member-ct1-impl'))).toBe(true);
 expect(screen.getByTestId('workspace-team-G1').textContent).toContain('G1');
 expect(screen.getByTestId('workspace-question-q').textContent).toContain('CT1 · Console input-flood test');
 await fireEvent.click(screen.getByTestId('workspace-member-ct1-impl'));
 expect(screen.getByRole('tab', {name: /CT1 · Implementer/})).toBeTruthy();
});

test('a member brief renders as Markdown above its turns, on a divider that remembers its place', async () => {
 localStorage.removeItem('wash.agent.workspace.member.split');
 const f = frame();
 f.workspace!.assignments = [{id:'a1',assigner:'lead',member_id:'lead',text:'## Timer\nUse a **monotonic** clock.',state:'completed',result:'- done\n- tests pass'}];
 render(() => <WorkspaceLayout frame={f} onAction={vi.fn()}>Conversation</WorkspaceLayout>);
 await fireEvent.click(screen.getByTestId('workspace-member-lead'));
 const brief = screen.getByTestId('workspace-assignment-a1');
 expect(brief.textContent).toContain('monotonic');
 expect(brief.textContent).not.toContain('**');
 expect(brief.textContent).not.toContain('## ');
 const panes = screen.getByTestId('workspace-member-panes');
 expect(panes.style.gridTemplateRows).toContain('35fr');
 const divider = screen.getByTestId('workspace-member-splitter');
 await fireEvent.keyDown(divider, {key:'ArrowDown'});
 expect(panes.style.gridTemplateRows).toContain('37fr');
 expect(localStorage.getItem('wash.agent.workspace.member.split')).toBe('37');
 await fireEvent.keyDown(divider, {key:'End'});
 expect(divider.getAttribute('aria-valuenow')).toBe('85');
});

test('a decision asked on a QA thread needs the owner once, not twice', () => {
 const f=frame();
 f.workspace!.qa=[thread({id:'Q1',node:'K5',title:'Clock source',assignee:'lead',state:'awaiting-owner',blocking:false,revision:2}),thread({id:'Q2',node:'K5',title:'Tick rate',assignee:'lead',state:'awaiting-owner',blocking:false,revision:2})];
 f.workspace!.messages=[message({id:'d',sender:'lead',recipient:'human',type:'decision_request',body:'Which clock?',delivery:'recorded',thread_id:'Q1'})];
 f.questions=[question({id:'d',member_id:'lead'})];
 render(()=> <WorkspaceLayout frame={f} onAction={()=>{}}>Conversation</WorkspaceLayout>);
 expect(screen.getAllByTestId(/^workspace-question-for-/)).toHaveLength(1);
 expect(screen.queryByText(/Owner question: Clock source/)).toBeNull();
 expect(screen.getByText(/Owner question: Tick rate/)).toBeTruthy();
});

// Inside a milestone, nodes sit in boxes by dependency depth, with one arrow
// from each depth to the next instead of a line per need; a node's detail
// links the commits its body names into the project's repo.
test('the plan draws dependency levels inside a milestone and links a finished node\'s commits', async () => {
 const f=frame(); f.workspace!.repo_url='https://github.com/sirmick/redoubt';
 f.workspace!.plan!.push({id:'alarm',title:'Alarm',parent:'M1',needs:['timer'],state:'done',revision:1,body:'Built in cf445aa0c, merged 20261007 as c25fdbaa6; see cf445aa0c.'});
 localStorage.setItem('wash.agent.plan.showDone','1'); // alarm is done; see it in full
 render(() => <WorkspaceLayout frame={f} onAction={()=>{}}>Conversation</WorkspaceLayout>);
 await fireEvent.click(screen.getByTestId('workspace-plan-link'));
 expect(screen.getByTestId('workspace-plan-level-M1/0').textContent).toContain('No dependencies · 1');
 expect(screen.getByTestId('workspace-plan-level-M1/1').textContent).toContain('Depth 1');
 expect(screen.getByTestId('workspace-plan-edge-M1/0-M1/1')).toBeTruthy();
 expect(screen.queryByTestId('workspace-plan-edge-timer-alarm')).toBeNull();
 await fireEvent.click(screen.getByTestId('workspace-plan-node-alarm'));
 expect(screen.getByTestId('workspace-plan-commits').querySelectorAll('a').length).toBe(2);
 expect(screen.getByTestId('workspace-plan-commit-cf445aa0c').getAttribute('href')).toBe('https://github.com/sirmick/redoubt/commit/cf445aa0c');
 expect(screen.queryByTestId('workspace-plan-commit-20261007')).toBeNull();
 localStorage.removeItem('wash.agent.plan.showDone');
});

test('the Questions tab is a card per thread, open ones expanded and resolved ones closed', async () => {
 const f=frame();
 f.workspace!.qa=[thread({id:'q1',node:'K5',title:'Wakeup bound',assignee:'lead',state:'open',blocking:true}),thread({id:'q2',node:'K6',title:'Settled',assignee:'lead',state:'resolved'})];
 f.qa_markdown='# Workspace QA\n\nQuestions.\n\n## K5 · q1 — Wakeup bound\n\nStatus: **open**\n\n### Architect · Question\n\n> How long?\n\n## K6 · q2 — Settled\n\nStatus: **resolved**\n';
 render(() => <WorkspaceLayout frame={f} onAction={()=>{}}>Conversation</WorkspaceLayout>);
 await fireEvent.click(screen.getByTestId('workspace-question-q1'));
 const q1=screen.getByTestId('workspace-qa-thread-q1') as HTMLDetailsElement, q2=screen.getByTestId('workspace-qa-thread-q2') as HTMLDetailsElement;
 expect(q1.open).toBe(true); expect(q2.open).toBe(false);
 expect(q1.querySelector('summary')!.textContent).toContain('open');
 expect(q1.querySelector('summary')!.textContent).toContain('K5 · q1');
 expect(q1.querySelector('summary')!.textContent).toContain('Architect');
 expect(q1.textContent).toContain('How long?');
 expect(screen.getByTestId('workspace-qa-threads').textContent).toContain('Questions.');
});

// Done work folds into a chip until asked for; picking a node draws its own
// needs over the standing level arrows and says how many each way.
test('the plan folds done nodes, unfolds on request, and draws a picked node\'s needs', async () => {
 localStorage.removeItem('wash.agent.plan.showDone');
 const f=frame();
 f.workspace!.plan!.push({id:'old',title:'Old work',parent:'M1',state:'done',revision:1},{id:'next',title:'Next',parent:'M1',needs:['timer'],state:'todo',revision:1});
 render(() => <WorkspaceLayout frame={f} onAction={()=>{}}>Conversation</WorkspaceLayout>);
 await fireEvent.click(screen.getByTestId('workspace-plan-link'));
 expect(screen.getByTestId('workspace-plan-done-M1/0/done').textContent).toContain('1 done');
 expect(screen.queryByTestId('workspace-plan-node-old')).toBeNull();
 expect(screen.queryByTestId('workspace-plan-need-timer-next')).toBeNull();
 await fireEvent.click(screen.getByTestId('workspace-plan-node-timer'));
 expect(screen.getByTestId('workspace-plan-need-timer-next')).toBeTruthy();
 expect(screen.getByTestId('workspace-plan-hint').textContent).toBe('timer: 0 needed · 1 waiting on it');
 expect(screen.getByTestId('workspace-plan-frontier').textContent).toBe('ahead: 1 → 1 (2 left) · narrow: one agent could close this');
 await fireEvent.click(screen.getByTestId('workspace-plan-done-M1/0/done'));
 expect(screen.getByTestId('workspace-plan-node-old')).toBeTruthy();
 expect(screen.queryByTestId('workspace-plan-done-M1/0/done')).toBeNull();
 expect((screen.getByTestId('workspace-plan-show-done') as HTMLInputElement).checked).toBe(true);
 localStorage.removeItem('wash.agent.plan.showDone');
});

// The frame's QA document is bounded; a card cut short asks for the whole
// thread when it opens and then shows every event, kinds marked.
test('a Questions card cut short loads the whole thread when opened', async () => {
 const f=frame();
 f.workspace!.qa=[thread({id:'q1',node:'K5',title:'Open one',assignee:'lead',state:'open'}),thread({id:'q2',node:'K6',title:'Settled',assignee:'lead',state:'resolved',archived:true})];
 f.qa_markdown='# Workspace QA\n\n## K5 · q1 — Open one\n\nStatus: **open**\n\n## K6 · q2 — Settled\n\nStatus: **resolved**\n\nEvents are in the thread\'s file; read them with workspace_get view=qa and thread_id.\n';
 const [value,setValue]=createSignal<{frame:agentproto.WorkspaceState;result?:agentproto.WorkspaceResult}>({frame:f});
 const onAction=vi.fn();
 render(() => <WorkspaceLayout frame={value().frame} result={value().result} onAction={onAction}>Conversation</WorkspaceLayout>);
 await fireEvent.click(screen.getByTestId('workspace-question-q1'));
 expect((screen.getByTestId('workspace-qa-thread-q1') as HTMLDetailsElement).open).toBe(true);
 const card=screen.getByTestId('workspace-qa-thread-q2') as HTMLDetailsElement;
 expect(card.open).toBe(false);
 expect(onAction).not.toHaveBeenCalledWith('qa_thread',expect.anything());
 card.open=true; await fireEvent(card,new Event('toggle'));
 expect(onAction).toHaveBeenCalledWith('qa_thread',{thread_id:'q2'});
 expect(screen.getByTestId('workspace-qa-cut-q2').textContent).toContain('loading');
 const full=thread({id:'q2',node:'K6',title:'Settled',assignee:'lead',state:'resolved',events:[
  {id:'e1',author:'lead',kind:'question',body:'Why?',created_at:0},{id:'e2',author:'human',kind:'answer',body:'Because.',created_at:1,answers:'e1'},
  {id:'e3',author:'human',kind:'answer',body:'Also this.',created_at:2,answers:'e1',answers_inferred:true}]});
 setValue({frame:f,result:{kind:'workspace_result',key:'acp:1',operation:'qa_thread',thread:full}});
 const events=screen.getByTestId('workspace-qa-events-q2');
 expect(events.textContent).toContain('Why?');
 expect(events.textContent).toContain('Because.');
 expect(screen.getByTestId('workspace-qa-event-e2').getAttribute('data-kind')).toBe('answer');
 expect(events.textContent).toContain('Owner');
 // Answers sit under the question they answer, an inferred one saying so.
 const replies=screen.getByTestId('workspace-qa-replies-e1');
 expect(replies.contains(screen.getByTestId('workspace-qa-event-e2'))).toBe(true);
 expect(screen.getByTestId('workspace-qa-answers-e2').textContent).toBe('↳ answers the above');
 expect(screen.getByTestId('workspace-qa-answers-e3').textContent).toBe('↳ probably answers the above');
});

test('a closing workspace wears a Closing chip on the Plan toolbar', async () => {
 const f=frame(); f.workspace!.phase='closing';
 render(() => <WorkspaceLayout frame={f} onAction={()=>{}}>Conversation</WorkspaceLayout>);
 await fireEvent.click(screen.getByTestId('workspace-plan-link'));
 expect(screen.getByTestId('workspace-plan-phase').textContent).toBe('Closing');
 const open=frame();
 cleanup(); render(() => <WorkspaceLayout frame={open} onAction={()=>{}}>Conversation</WorkspaceLayout>);
 await fireEvent.click(screen.getByTestId('workspace-plan-link'));
 expect(screen.queryByTestId('workspace-plan-phase')).toBeNull();
});

test('references share the workspace splitter and a jump restores the conversation', () => {
  const [shown, setShown] = createSignal(false);
  const [target, setTarget] = createSignal<{ seq: number }>();
  render(() => <WorkspaceLayout frame={frame()} onAction={() => {}} jumpTo={target}
    references={<aside>File index</aside>} showReferences={shown()} toggleReferences={() => setShown(!shown())}>
    <textarea aria-label="Draft" />
  </WorkspaceLayout>);
  const draft = screen.getByLabelText('Draft');
  fireEvent.click(screen.getByRole('tab', { name: 'Plan' }));
  fireEvent.click(screen.getByText('References'));
  expect(screen.getByText('File index')).toBeTruthy();
  expect(screen.queryByTestId('workspace-sidebar')).toBeNull();
  setTarget({ seq: 7 });
  expect(screen.getByRole('tab', { name: 'Conversation' }).getAttribute('aria-selected')).toBe('true');
  expect(screen.getByLabelText('Draft')).toBe(draft);
  fireEvent.click(screen.getByText('Workspace'));
  expect(screen.getByTestId('workspace-sidebar')).toBeTruthy();
});
