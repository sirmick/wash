import type * as S from './generated/source';
export type Requests = {
    overview: S.OverviewRequest;
    inspect: S.InspectRequest;
    search: S.SearchRequest;
    related: S.RelatedRequest;
    history: S.HistoryRequest;
    status: S.StatusRequest;
    scan: S.ScanRequest;
    open: S.OpenRequest;
};
export type Results = {
    overview: S.OverviewResult;
    inspect: S.InspectResult;
    search: S.SearchResult;
    related: S.RelatedResult;
    history: S.HistoryResult;
    status: S.StatusResult;
    scan: S.ScanResult;
    open: S.OpenResult;
};
export type View = 'overview' | 'search' | 'related' | 'history';
export interface Saved {
    root: string;
    binding: string;
    view: View;
    query: string;
    mode?: 'all'|'symbols'|'files'|'text';
    language?: string;
    symbolKind?: string;
    prefix?: string;
    selection: string;
    jobID: string;
    tab?: View | 'log';
    log?: string[];
    center?: string;
}
export const initial: Saved = { root: '', binding: '', view: 'overview', query: '', selection: '', jobID: '' };
export function display(v: S.Text | undefined): string { return v === undefined ? '' : typeof v === 'string' ? JSON.stringify(v).slice(1, -1) : `base64:${v.base64}`; }
// A display window within the returned excerpt, never a second search/ranking
// pass. The original hit and its exact Inspect selector remain unchanged.
export function snippet(text: S.Text, query: string): string {
    if (typeof text !== 'string') return display(text);
    const lines = text.split('\n');
    const term = query.trim().split(/\s+/)[0]?.toLowerCase();
    const match = term ? lines.findIndex(line => line.toLowerCase().includes(term)) : -1;
    const start = Math.max(0, match - 1);
    const end = Math.min(lines.length, start + 4);
    return `${start ? '…\n' : ''}${lines.slice(start, end).join('\n')}${end < lines.length ? '\n…' : ''}`;
}
export function ancestors(path: S.Path): S.Path[] {
    const bytes = typeof path === 'string' ? path : atob(path.base64);
    const out: S.Path[] = ['.'];
    for (let i = 0; i < bytes.length; i++)
        if (bytes[i] === '/')
            out.push(typeof path === 'string' ? bytes.slice(0, i) : { base64: btoa(bytes.slice(0, i)) });
    return out;
}
// Browser request numbers are integers in the generated domain schemas. Reject
// unsafe values before JSON serialization can hide precision loss or NaN.
export function safeRequestNumbers(value: unknown): boolean {
    if (typeof value === 'number') return Number.isSafeInteger(value);
    if (Array.isArray(value)) return value.every(safeRequestNumbers);
    if (value && typeof value === 'object') return Object.values(value).every(safeRequestNumbers);
    return true;
}
export function integerLabel(value: number | undefined): string {
    if (value === undefined) return '—';
    return Number.isSafeInteger(value) ? String(value) : 'unsupported: outside exact browser integer range';
}
export function rangeLabel(range: S.Range | undefined): string {
    if (!range) return '—';
    if (![range.start.byte, range.end.byte, range.start.line, range.end.line, range.start.column, range.end.column].every(Number.isSafeInteger))
        return 'unsupported: byte range exceeds exact browser integer range';
    return `${range.start.byte}–${range.end.byte}`;
}
export const terminal = (j: S.WireJob) => ['succeeded', 'failed', 'canceled'].includes(j.state);
export class Client {
    private serial = 0;
    private detached = false;
    private pending = new Map<string, {
        resolve: (r: S.WireSDKResponse) => void;
        reject: (e: unknown) => void;
        timer: ReturnType<typeof setTimeout>;
    }>();
    constructor(private send: (m: S.WireSDKRequest) => void, readonly job: (j: S.WireJob, mutation?: boolean) => void) { }
    receive(m: S.WireSDKResponse) {
        if (m.kind === 'source_job' && m.job) {
            this.job(m.job);
            return;
        }
        const p = m.id ? this.pending.get(m.id) : undefined;
        if (!p)
            return;
        clearTimeout(p.timer);
        this.pending.delete(m.id!);
        m.error ? p.reject({ ...m.error, ...(m.active_job_id ? { active_job_id: m.active_job_id } : {}) }) : p.resolve(m);
    }
    request(m: Omit<S.WireSDKRequest, 'id'>): Promise<S.WireSDKResponse> {
        if (this.detached)
            return Promise.reject({ code: 'detached', message: 'Window detached', retryable: false });
        if (!safeRequestNumbers(m)) return Promise.reject({code: 'invalid_argument', message: 'Request numbers must be safe integers; no request was sent.', retryable: false});
        const id = `ui-${++this.serial}`;
        return new Promise((resolve, reject) => { const timer = setTimeout(() => { this.pending.delete(id); reject({ code: 'io_failure', message: 'Service response unavailable; reconnect to check the job. No action was replayed.', retryable: false }); }, 15000); this.pending.set(id, { resolve, reject, timer }); this.send({ ...m, id }); });
    }
    async call<K extends keyof Requests>(binding: string, operation: K, args: Requests[K]): Promise<Results[K]> {
        let r = await this.request({ kind: 'source_call', binding_id: binding, operation, arguments: args });
        if (!r.job)
            throw { code: 'io_failure', message: 'Service omitted job', retryable: false };
        this.job(r.job, operation === 'scan' || (operation === 'history' && (args as S.HistoryRequest).enrich));
        while (!terminal(r.job!)) {
            await new Promise(resolve => setTimeout(resolve, 350));
            r = await this.request({ kind: 'source_job_get', job_id: r.job!.id });
            if (!r.job)
                throw { code: 'io_failure', message: 'Job unavailable', retryable: false };
            this.job(r.job, operation === 'scan' || (operation === 'history' && (args as S.HistoryRequest).enrich));
        }
        if (r.job!.error)
            throw r.job!.error;
        if (r.job!.state !== 'succeeded' || r.job!.result_unavailable || r.job!.result === undefined)
            throw { code: r.job!.state === 'canceled' ? 'canceled' : 'io_failure', message: r.job!.outcome_unknown ? 'Job outcome unknown; check status.' : 'Job result unavailable.', retryable: false };
        return r.job!.result as Results[K];
    }
    dispose() { this.detached = true; for (const p of this.pending.values()) {
        clearTimeout(p.timer);
        p.reject({ code: 'detached', message: 'Window detached', retryable: false });
    } this.pending.clear(); }
}
// A page belongs to one immutable request (including binding and filters).
export class Pages<K extends View> {
    epoch = 0;
    revision = '';
    cursor = '';
    stale = false;
    result?: Results[K];
    constructor(readonly operation: K, public binding: string, public args: Requests[K]) { }
    invalidate() { this.epoch++; }
    async load(client: Client, more = false): Promise<boolean> {
        if (more && (this.stale || !this.cursor))
            return false;
        const epoch = ++this.epoch;
        const args = { ...this.args, ...(more ? { revision: this.revision, cursor: this.cursor } : {}) };
        try {
            const r = await client.call(this.binding, this.operation, args);
            if (epoch !== this.epoch)
                return false;
            if (more && this.revision !== r.revision) {
                this.stale = true;
                throw { code: 'stale_revision', message: 'The index changed during paging.', current_revision: r.revision, retryable: false };
            }
            if (more && this.result) {
                const merged = { ...r } as any;
                for (const key of ['components', 'hits', 'edges', 'commits', 'changes'])
                    if (key in r)
                        merged[key] = [...((this.result as any)[key] ?? []), ...((r as any)[key] ?? [])];
                this.result = merged;
            }
            else
                this.result = r;
            this.revision = r.revision;
            this.cursor = r.next_cursor ?? '';
            this.stale = false;
            return true;
        }
        catch (e) {
            if (epoch !== this.epoch)
                return false;
            if ((e as S.APIError).code === 'stale_revision')
                this.stale = true;
            throw e;
        }
    }
}
