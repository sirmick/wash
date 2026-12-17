import { createSignal } from 'solid-js';
import { test, expect, afterEach, vi } from 'vitest';
import { render, cleanup, waitFor, fireEvent } from '@solidjs/testing-library';
import { PathLinksProvider, pathResolver } from './path-links';
import { Markdown } from './markdown.tsx';

afterEach(cleanup);

test('fenced code accepts common agent info strings and tilde fences', () => {
  const { container } = render(() => (
    <Markdown
      text={[
        '```shell-session',
        '$ pnpm test',
        '```',
        '',
        '```c++',
        'int main();',
        '```',
        '',
        '~~~text',
        'literal',
        '~~~',
      ].join('\n')}
    />
  ));

  const blocks = Array.from(container.querySelectorAll('pre'));
  expect(blocks).toHaveLength(3);
  expect(blocks.map((b) => b.textContent)).toEqual(['$ pnpm test', 'int main();', 'literal']);
  expect(container.textContent).not.toContain('```shell-session');
  expect(container.textContent).not.toContain('~~~text');
});

// docs/Review-findings.md P2 → agent: "copy a single code block",
// "syntax highlighting in fences".
test('a fenced block carries a copy button that copies only that block', async () => {
  const copied: string[] = [];
  (window as unknown as { wash: { clipboardSetText: (s: string) => void } }).wash = {
    clipboardSetText: (s: string) => copied.push(s),
  };

  const { container } = render(() => (
    <Markdown text={['before', '', '```sh', 'make test', '```', '', '```', 'other', '```'].join('\n')} />
  ));

  const buttons = Array.from(container.querySelectorAll('[data-testid="markdown-copy"]')) as HTMLButtonElement[];
  expect(buttons).toHaveLength(2);
  buttons[0].click();
  expect(copied).toEqual(['make test']);
  expect(buttons[0].textContent).toBe('Copied');
});

test('a fence with a known language is coloured; an unknown one is left plain', () => {
  const { container } = render(() => (
    <Markdown text={['```ts', 'const x = 1;', '```', '', '```shell-session', 'const x = 1;', '```'].join('\n')} />
  ));

  const pres = Array.from(container.querySelectorAll('pre'));
  expect(pres).toHaveLength(2);
  // The text is untouched by highlighting — the spans concatenate back.
  expect(pres.map((p) => p.textContent)).toEqual(['const x = 1;', 'const x = 1;']);
  expect(pres[0].querySelectorAll('span').length).toBeGreaterThan(0);
  expect(pres[1].querySelectorAll('span')).toHaveLength(0);
});

test('loose ordered lists retain numbering across blank lines and explicit starts', () => {
 const {container}=render(()=><Markdown text={'1. First\n\n2. Second\n\n3. Third\n\nA paragraph.\n\n7. Seventh\n8. Eighth'}/>);
 expect(container.textContent).toBe('1.First2.Second3.ThirdA paragraph.7.Seventh8.Eighth');
});
test('Markdown lists numbered with repeated ones count forward while streaming', () => {
 const {container}=render(()=><Markdown text={'1. First\n\n1. Second\n\n1. Third\n\n'}/>);
 expect(container.textContent).toBe('1.First2.Second3.Third');
});

// A teammate's inbox message rendered its Markdown raw (seen live: a
// "**Delivered:**" report). A human's message stays literal.
test('a workspace message renders a teammate body as Markdown and a human one literally', async () => {
  const { Collaboration } = await import('./agent-session.tsx');
  const teammate = render(() => (
    <Collaboration text={'G1 implementer (b2e9) · result\n\n**Delivered:** 6 files\n\n- one\n- two'} />
  ));
  expect(teammate.container.querySelector('strong')?.textContent).toBe('Delivered:');
  expect(teammate.container.textContent).toContain('•one');
  expect(teammate.container.textContent).not.toContain('- one');
  expect(teammate.container.textContent).toContain('G1 implementer (b2e9) · result');
  expect(teammate.container.textContent).not.toContain('**');
  cleanup();
  const human = render(() => <Collaboration text={'human · decision_response\n\ngo with **A**'} />);
  expect(human.container.querySelector('strong')).toBeNull();
  expect(human.container.textContent).toContain('go with **A**');
});

// Wash's approval verdicts render as a coloured row, not transcript prose.
test('a decision event renders as a distinct approved or refused row', async () => {
  const { DecisionRow } = await import('./agent-session.tsx');
  const ok = render(() => (
    <DecisionRow e={{ seq: 1, kind: 'decision', status: 'allow', title: 'Bash', detail: "python3 - <<'EOF' …", reason: 'yolo', at_ms: 0 }} />
  ));
  const row = ok.getByTestId('agent-decision');
  expect(row.dataset.status).toBe('allow');
  expect(row.textContent).toContain('✓ Auto-approved');
  expect(row.textContent).toContain('Bash');
  expect(row.textContent).toContain('yolo');
  cleanup();
  const no = render(() => (
    <DecisionRow e={{ seq: 2, kind: 'decision', status: 'cancelled', title: 'Bash', detail: 'rm -rf build', reason: 'nobody answered in time', at_ms: 0 }} />
  ));
  expect(no.getByTestId('agent-decision').textContent).toContain('✕ Not approved');
  expect(no.getByTestId('agent-decision').textContent).toContain('nobody answered in time');
});

// Anything that looks like a web address is clickable, with or without
// link markup; only http(s) is, and prose punctuation stays prose.
test('web addresses are anchors: bare, in link markup, and never for other schemes', () => {
  const { container } = render(() => (
    <Markdown text={'I created Standup — Tue (https://docs.google.com/document/d/1Ranb_5TY/edit). See [the doc](https://example.com/a_b) and [run](javascript:alert(1)), or https://x.y/z.'} />
  ));
  const anchors = Array.from(container.querySelectorAll('a'));
  expect(anchors.map((a) => a.getAttribute('href'))).toEqual(['https://docs.google.com/document/d/1Ranb_5TY/edit', 'https://example.com/a_b', 'https://x.y/z']);
  expect(anchors[1].textContent).toBe('the doc');
  for (const a of anchors) {
    expect(a.getAttribute('target')).toBe('_blank');
    expect(a.getAttribute('rel')).toBe('noopener noreferrer');
  }
  expect(container.textContent).toContain('(https://docs.google.com/document/d/1Ranb_5TY/edit).');
  expect(container.textContent).toContain('run (javascript:alert(1))');
  expect(container.querySelector('em')).toBeNull();
});

// The URLs an agent most wants clicked are the ones it dresses up.
test('a URL in bold, in backticks or in a fence is a link', () => {
  const { container } = render(() => (
    <Markdown text={[
      'Your server is at **https://172.16.16.74:8090/**.',
      '- **Windows zip:** `http://172.16.16.74:8095/executor-windows.zip`. Done.',
      '',
      '```sh',
      'curl http://192.168.2.2/login.html',
      '```',
    ].join('\n')} />
  ));
  const hrefs = [...container.querySelectorAll('a')].map((a) => a.getAttribute('href'));
  expect(hrefs).toEqual([
    'https://172.16.16.74:8090/',
    'http://172.16.16.74:8095/executor-windows.zip',
    'http://192.168.2.2/login.html',
  ]);
  expect(container.querySelector('code a')).not.toBeNull();
  expect(container.querySelector('pre')?.textContent).toBe('curl http://192.168.2.2/login.html');
});

test("a Markdown link's target keeps its brackets", () => {
  const { container } = render(() => (
    <Markdown text={'([Wikipedia](https://en.wikipedia.org/wiki/Glider_(video_game)), [GitHub](https://github.com/x/y))'} />
  ));
  expect([...container.querySelectorAll('a')].map((a) => [a.textContent, a.getAttribute('href')])).toEqual([
    ['Wikipedia', 'https://en.wikipedia.org/wiki/Glider_(video_game)'],
    ['GitHub', 'https://github.com/x/y'],
  ]);
  expect(container.textContent).toBe('(Wikipedia, GitHub)');
});

test('an underscore inside a word is not emphasis', () => {
  const { container } = render(() => <Markdown text={'Checking provisioning/fat_cfm.py and merge_gate.sh, _really_.'} />);
  expect([...container.querySelectorAll('em')].map((e) => e.textContent)).toEqual(['really']);
});

test('inline filenames with spaces, command arguments and local file URLs resolve independently', async () => {
  const names = ['my report.md', 'src/main.go', 'file:///tmp/report%20one.md'];
  const resolver = pathResolver({
    probe: async (tokens) => tokens.filter((token) => names.includes(token)).map((token) => ({ token, path: token })),
    open: () => {},
  });
  const { container } = render(() => (
    <PathLinksProvider resolver={resolver}>
      <Markdown text="`my report.md` and `cat src/main.go` and file:///tmp/report%20one.md" />
    </PathLinksProvider>
  ));
  await waitFor(() => expect([...container.querySelectorAll('[data-testid="agent-path-link"]')].map((a) => a.textContent)).toEqual(names));
});

test('renders TeX in prose, table cells and multiline display blocks', async () => {
  const { container } = render(() => (
    <Markdown text={String.raw`Angle \(\theta\)

| Power |
| --- |
| \(6.6 \times 10^{11}\) W |

\[
p=\frac{1-\cos\theta}{2}
+ x_1
\]

$$y^2$$`} />
  ));
  await waitFor(() => expect(container.querySelectorAll('math')).toHaveLength(4));
  expect(container.querySelector('td math msup')).toBeTruthy();
  expect(container.querySelectorAll('math[display="block"]')).toHaveLength(2);
  expect(container.querySelector('math mfrac')).toBeTruthy();
  expect(container.querySelector('math msub')).toBeTruthy();
  expect(container.querySelector('annotation')?.textContent).toBe('\\theta');
});

test('leaves code, prices, unsafe and unsupported TeX literal', async () => {
  const source = [
    '`\\(x\\)` costs $5 or $10',
    '~~~tex', '\\[x\\]', '~~~',
    String.raw`\(\unknown{x}\) \(\href{https://example.org}{x}\) \(y\)`,
  ].join('\n');
  const { container } = render(() => <Markdown text={source} />);
  await waitFor(() => expect(container.querySelector('math mi')?.textContent).toBe('y'));
  expect(container.querySelectorAll('math')).toHaveLength(1);
  expect(container.querySelector('a')).toBeNull();
  expect(container.textContent).toContain('\\(x\\) costs $5 or $10');
  expect(container.querySelector('pre')?.textContent).toBe('\\[x\\]');
  expect(container.textContent).toContain('\\(\\unknown{x}\\)');
});

test('a streamed display becomes math only when closed', async () => {
  const [text, setText] = createSignal('\\[\nx^2');
  const { container } = render(() => <Markdown text={text()} />);
  expect(container.textContent).toBe(text());
  setText(text() + '\n\\]');
  await waitFor(() => expect(container.querySelector('math msup')).toBeTruthy());
});

test('sandbox images require a confirmed hit, use the file transport and stay clickable on failure', async () => {
  const url = vi.fn(async () => 'blob:chart');
  const open = vi.fn();
  const resolver = pathResolver({
    probe: async tokens => tokens.filter(t => t === 'sandbox:/tmp/chart.png').map(token =>
      ({ token, path: '/tmp/chart.png', artifact: 'image' as const })),
    files: { url, read: vi.fn(), dispose: vi.fn() },
    open,
  });
  const v = render(() => (
    <PathLinksProvider resolver={resolver}>
      <Markdown text={'![chart](sandbox:/tmp/chart.png) ![absent](sandbox:/tmp/missing.png) ![offline](https://example.org/no.png)'} />
    </PathLinksProvider>
  ));
  const image = await v.findByAltText('chart');
  expect(image.getAttribute('src')).toBe('blob:chart');
  expect(v.container.querySelectorAll('img')).toHaveLength(1);
  expect(url).toHaveBeenCalledTimes(1);
  expect(url).toHaveBeenCalledWith('sandbox:/tmp/chart.png', { dim: 960 });
  expect(v.container.textContent).not.toContain('!chart');
  fireEvent.error(image);
  fireEvent.click(await v.findByText('chart'));
  expect(open.mock.calls[0][0].path).toBe('/tmp/chart.png');
});

test('sandbox URLs in prose and inline code use the ordinary path handler', async () => {
  const open = vi.fn();
  const resolver = pathResolver({
    probe: async tokens => tokens.map(token => ({ token, path: '/tmp/notes.txt' })),
    open,
  });
  const v = render(() => (
    <PathLinksProvider resolver={resolver}>
      <Markdown text={'See sandbox:/tmp/notes.txt or `sandbox:/tmp/notes.txt`.'} />
    </PathLinksProvider>
  ));
  const links = await v.findAllByRole('link');
  expect(links).toHaveLength(2);
  fireEvent.click(links[1]);
  expect(open.mock.calls[0][0].token).toBe('sandbox:/tmp/notes.txt');
});
