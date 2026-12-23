import { tokens as t } from '@wash/ui';
export const exploreStyles=`
.sg .project{overflow-x:auto;margin:0 0 8px}
.sg .project-title,.sg .project-stats,.sg .hit-header,.sg .hit-actions,.sg .hit-outline{display:flex;align-items:center;flex-wrap:wrap;gap:8px}
.sg .project-title h2{font-size:1.28em;margin:0 auto 0 0;overflow-wrap:anywhere}
.sg .project-stats{margin:14px 0 10px;gap:8px 22px;color:${t.fgMuted};font:${t.type.textSm};font-variant-numeric:tabular-nums}
.sg .project-stats b{font-size:1.2em;color:${t.fg}}
.sg .project-bar{height:7px;display:flex;border-radius:4px;overflow:hidden;margin:8px 0}
.sg .project table{width:100%;border-collapse:collapse;font:${t.type.textSm};font-variant-numeric:tabular-nums}
.sg .project td,.sg .project th{text-align:right;padding:4px 5px;border-bottom:1px solid ${t.borderMenu};font-weight:400}
.sg .project th:first-child{text-align:left;white-space:nowrap}
.sg .project thead,.sg .project>small,.sg .hit-outline span{color:${t.fgMuted}}
.sg .project-dot{display:inline-block;width:8px;height:8px;border-radius:50%;margin-right:7px}
.sg .sg-link{cursor:pointer;color:${t.fgInfo};background:none;font:inherit;padding:0;border:0;text-align:left}
.sg .sg-link:hover,.sg .hit-outline button:hover{text-decoration:underline}
.sg .project-more{margin:8px 0;font:${t.type.textSm}}
.sg .project>small{margin-top:4px}
.sg .modes{display:flex;gap:2px;background:${t.bgInset};padding:2px;border-radius:${t.radiusMd};border:1px solid ${t.borderMenu}}
.sg .modes button,.sg .hit-outline button{background:transparent;border:none;cursor:pointer;color:inherit;font:${t.type.textSm};padding:4px 9px;border-radius:${t.radiusSm}}
.sg .modes button[aria-pressed=true],.sg .modes button:hover{background:${t.bgRowSelected};color:${t.fgInfo}}
.sg .search-tools select,.sg .search-tools input[aria-label="Path prefix"]{color:${t.fg};background:${t.bgInset};padding:5px 8px;font:${t.type.textSm};max-width:160px;border:1px solid ${t.borderMenu};border-radius:${t.radiusSm}}
.sg .hit-header>svg{color:${t.accentViolet}}
.sg .hit-title{font:${t.type.monoMd};overflow-wrap:anywhere}
.sg .hit-actions{margin-left:auto;gap:3px}
.sg .hit-outline{margin:5px 0}
.sg .hit-outline button{background:${t.bgInset};font:${t.type.monoSm};padding:4px 7px}
.sg .hit-outline span{font:${t.type.textSm}}
.sg .readme{line-height:1.55;overflow-wrap:anywhere}
`;
