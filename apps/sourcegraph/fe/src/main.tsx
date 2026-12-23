import { defineWashApp, tokens } from '@wash/ui';
import { App } from './view';
defineWashApp('wash-app-sourcegraph', props => <App {...props}/>, { style: `display:flex;width:100%;height:100%;overflow:hidden;background:${tokens.bgWindow};color:${tokens.fg};font:${tokens.type.textMd}` });
