import mermaid from 'mermaid';
import { renderer } from './frame';

renderer(async (source) => {
  if (/^\s*---|%%\s*\{|^\s*click\s/im.test(source)) throw Error();
  mermaid.initialize({
    startOnLoad: false,
    securityLevel: 'strict',
    htmlLabels: false,
    suppressErrorRendering: true,
    maxEdges: 500,
    flowchart: { useMaxWidth: false },
  });
  return (await mermaid.render('diagram', source)).svg;
});
