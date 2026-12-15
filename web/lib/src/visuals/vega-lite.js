import { compile } from 'vega-lite';
import { View, parse } from 'vega';
import { expressionInterpreter } from 'vega-interpreter';
import { renderer } from './frame';

renderer(async (source) => {
  const spec = JSON.parse(source, (key, value) => {
    if (['url', 'href', '__proto__', 'constructor', 'prototype'].includes(key)) throw Error();
    return value;
  });
  const type = spec.mark?.type ?? spec.mark;
  if (
    !['bar', 'line', 'area', 'point', 'rect', 'circle'].includes(type) ||
    !Array.isArray(spec.data?.values) ||
    spec.data.values.length > 2000
  )
    throw Error();
  for (const dimension of [spec.width, spec.height]) {
    if (dimension !== undefined && !(Number.isFinite(dimension) && dimension > 0 && dimension <= 2048))
      throw Error();
  }
  const { spec: chart } = compile({
    width: 540,
    height: 300,
    ...spec,
    mark: { tooltip: true, ...(typeof spec.mark === 'string' ? { type } : spec.mark) },
  });
  const view = new View(parse(chart, {}, { ast: true }), {
    renderer: 'canvas',
    expr: expressionInterpreter,
    tooltip: (_, __, value) => {
      const canvas = document.querySelector('canvas');
      if (canvas)
        canvas.title =
          value && typeof value === 'object'
            ? Object.entries(value)
                .map(([k, v]) => k + ': ' + v)
                .join('\n')
            : String(value ?? '');
    },
  });
  await view.initialize(document.body).runAsync();
  return document.querySelector('canvas');
});
