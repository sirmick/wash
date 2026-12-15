import { renderToString } from '@plantuml/core';
import { renderer } from './frame';

renderer(async (source) => {
  if (!/^@startuml\b[\s\S]*@enduml$/i.test(source.trim()) || /^\s*!/m.test(source)) throw Error();
  const svg = await new Promise((resolve, reject) =>
    renderToString(source.split('\n'), resolve, reject, { maxSvgSize: 8192 }),
  );
  if (/syntax error|class="error"/i.test(svg)) throw Error();
  return svg;
});
