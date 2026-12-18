import type { Component } from 'solid-js';
import { fmtClockTime } from './format';
import { severityColor } from './severity';
import { tokens } from './tokens';

// Keep the timestamp and source together. Once a useful message column
// no longer fits, the message takes the full next line, including long IDs.
export const LogRow: Component<{
  'data-testid': string;
  timestamp: number;
  source: string;
  priority: number;
  message: string;
}> = (props) => (
  <div
    data-testid={props['data-testid']}
    style={{
      display: 'flex',
      'flex-wrap': 'wrap',
      'column-gap': `${tokens.spaceMd}px`,
      padding: `1px ${tokens.spaceMd}px`,
      'border-left': `2px solid ${severityColor(props.priority)}`,
    }}
  >
    <span style={{ color: tokens.fgMuted, 'min-width': '90px' }}>{fmtClockTime(props.timestamp)}</span>
    <span title={props.source} style={{
      color: severityColor(props.priority), width: '110px',
      'white-space': 'nowrap', overflow: 'hidden', 'text-overflow': 'ellipsis',
    }}>{props.source}</span>
    <span style={{ flex: '1 1 26ch', 'white-space': 'pre-wrap', 'overflow-wrap': 'anywhere' }}>
      {props.message}
    </span>
  </div>
);
