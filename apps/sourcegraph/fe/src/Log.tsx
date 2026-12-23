import { createEffect, createSignal, onCleanup } from 'solid-js';
import { Terminal, type TerminalAPI } from '@wash/ui';

// External-I/O mode: no shell/PTY and no executable input. Only our bounded,
// control-character-stripped diagnostic text is written into the shared widget.
export function Log(props: { lines: string[] }) {
    const [api, setAPI] = createSignal<TerminalAPI>();
    let previous: string[] = [];
    createEffect(() => {
        const term = api(), lines = props.lines;
        if (!term) return;
        const append = previous.length <= lines.length && previous.every((v, i) => lines[i] === v);
        if (!append) term.clearScreen();
        const added = append ? lines.slice(previous.length) : lines;
        if (added.length) term.write(added.map(line=>line.replace(/[\x00-\x08\x0b-\x1f\x7f-\x9f]/g,'')).join('\r\n') + '\r\n');
        previous = [...lines];
    });
    onCleanup(() => setAPI(undefined));
    return <div class="source-log" aria-label="Indexer log">
        <Terminal fontFamily="monospace" scrollback={2000} cursorBlink={false} onInput={() => {}}
            onReady={term => { const xterm=term.xterm(); if(xterm) xterm.options.disableStdin=true; setAPI(term); }}/>
        <pre class="source-log-accessible" role="log" aria-live="polite">{props.lines.join('\n')}</pre>
    </div>;
}
