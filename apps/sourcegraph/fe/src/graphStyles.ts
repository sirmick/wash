import { tokens as t } from '@wash/ui';

export const graphStyles = `
.sg main.rel-main{display:flex;padding:0;overflow:hidden;min-height:0}
.sg section.rel{position:relative;display:flex;flex-direction:column;flex:1;min-width:0;min-height:0;margin:0;container-type:inline-size}
.rel-tools,.rel-bottom,.rel-sites,.rel-toggle,.rel-zoom,.rel-tools button,.rel-tools label{display:flex;align-items:center;gap:5px}
.rel-tools,.rel-bottom,.rel-sites{flex-wrap:wrap;padding:6px 10px;font:${t.type.textSm};background:${t.bgMenu};border-bottom:1px solid ${t.borderMenu}}
.rel-tools>strong{flex:1;min-width:50px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.rel-tools select,.rel-list select{padding:3px;background:${t.bgInset};border:1px solid ${t.borderMenu};color:${t.fg};border-radius:${t.radiusSm}}
.rel-toggle{gap:0;background:${t.bgInset};border:1px solid ${t.borderMenu};border-radius:${t.radiusMd};padding:2px}
.rel button:not([data-wash-hit]){cursor:pointer;color:inherit;font:inherit;border:0;background:transparent}
.rel-toggle button,.rel-sites button{padding:4px 7px;border-radius:${t.radiusSm}}
.rel button[aria-pressed=true]:not([data-wash-hit]){background:${t.bgRowSelected};color:${t.fgInfo}}
.rel button:not(:disabled):hover{color:${t.fgInfo}}
.rel-filters{position:absolute;z-index:4;top:38px;right:10px;background:${t.bgMenu};border:1px solid ${t.borderMenu};box-shadow:${t.shadowModal};border-radius:${t.radiusMd};padding:12px;display:grid;gap:9px;overflow:auto;max-height:calc(100% - 80px);width:190px}
.rel-filters label:nth-child(7){border-top:1px solid ${t.borderMenu};padding-top:9px}
.rel .rel-message{padding:8px 12px;color:${t.fgMuted};font:${t.type.textSm}}
.rel-canvas{flex:1;position:relative;overflow:hidden;cursor:grab;touch-action:none;user-select:none;background-color:${t.bgInset};background-image:radial-gradient(color-mix(in srgb,${t.fgMuted} 20%,transparent) .8px,transparent .9px);background-size:18px 18px}
.rel-canvas:active{cursor:grabbing}
.rel-world{position:absolute;top:0;left:0;transform-origin:0 0}
.rel-world svg{display:block;overflow:visible}
.rel-hit{cursor:pointer}
.rel-hit:hover+path{stroke-width:3.5}
.rel .rel-world .rel-line{position:absolute;transform:translate(-50%,-50%);font:${t.type.textMd};border-radius:5px;padding:2px 5px;white-space:nowrap;background:${t.bgInset}}
.rel .rel-world .rel-line:hover{background:${t.bgRowSelected};text-decoration:underline}
.rel .rel-world .rel-node{position:absolute;display:flex;align-items:center;gap:8px;padding:8px 10px;text-align:left;border:1px solid color-mix(in srgb,${t.fgMuted} 52%, transparent);border-radius:7px;background:${t.bgWindow};box-shadow:0 2px 6px #0002}
.rel-node>svg{color:${t.accentCyan};flex:none}
.rel-node[data-kind=file]>svg{color:${t.accentViolet}}
.rel-node[data-kind=group]>svg{color:${t.accentAmber}}
.rel-node>span{display:grid;min-width:0;gap:4px}
.rel-node strong,.rel-node small{overflow:hidden;white-space:nowrap;text-overflow:ellipsis}
.rel-node strong{font:${t.type.monoMd};font-weight:600}
.rel-node small{font:${t.type.textSm};text-align:left}
.rel .rel-world .rel-node.center{border-color:${t.accentBlue};background:${t.bgRowSelected}}
.rel .rel-world .rel-node:is(:hover,.selected){outline:2px solid ${t.accentBlue};outline-offset:2px}
.rel-bottom,.rel-sites{border-top:1px solid ${t.borderMenu};border-bottom:0;gap:10px}
.rel-bottom{color:${t.fgMuted}}
.rel .rel-bottom button.rel-key{color:${t.accentAmber};display:flex;align-items:center;gap:4px;padding:0}
.rel-sites>span{flex:1 1 240px;line-height:1.45}
.rel-zoom{margin-left:auto}
.rel-sites{overflow:auto;max-height:85px}
.rel-list{flex:1;overflow:auto;padding:12px}
.rel-row{display:grid;grid-template-columns:minmax(0,1fr) auto;align-items:center;gap:4px;padding:8px 0;border-bottom:1px solid ${t.borderMenu};overflow-wrap:anywhere}
.rel-row small{grid-column:1/-1}
.rel-row button.rel-name{color:${t.fgInfo};text-align:left;font:${t.type.monoMd};padding:0}
.rel-row button:hover{text-decoration:underline}
@container (max-width:460px){.rel-tools>strong{min-width:55%}.rel-toggle{margin-left:auto}.rel-row{display:flex;flex-direction:column;align-items:flex-start}}
`;
