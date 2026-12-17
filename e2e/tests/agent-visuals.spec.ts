import { test, expect } from '@playwright/test';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

// Exercise the shipped bundles, including TeaVM after bundling and the
// opaque-origin sandbox. A DOM shim can't cover either.
test('completed agent visuals render locally, survive streaming and export', async ({ page }) => {
  const shell = new URL('../../web/shell/', import.meta.url);
  const html = readFileSync(new URL('index.html', shell), 'utf8');
  const requests: string[] = [];
  await page.route('**/*', (route) => {
    const { origin, pathname } = new URL(route.request().url());
    if (origin !== 'http://localhost') {
      requests.push(origin);
      return route.abort();
    }
    if (pathname.startsWith('/vendor/')) {
      return route.fulfill({ path: fileURLToPath(new URL('public' + pathname, shell)) });
    }
    return route.fulfill({
      contentType: 'text/html',
      body: html.split('</head>')[0] + '</head><body><main></main>',
    });
  });
  await page.goto('http://localhost/');
  const update = await page.evaluateHandle(async () => {
    const load = (id: string) => import(id);
    const { Markdown } = await load('@wash/ui');
    const { render } = await load('solid-js/web');
    const { createSignal } = await load('solid-js');
    const [text, set] = createSignal(
      '~~~mermaid\nflowchart TB\nsubgraph Workers\nA["Task<br/>queue"] <--> B[("DB")]\nend',
    );
    render(
      () =>
        Markdown({
          get text() {
            return text();
          },
        }),
      document.querySelector('main'),
    );
    return (suffix: string) => set(text() + suffix);
  });
  await expect(page.locator('pre')).toContainText('flowchart');
  await expect(page.locator('iframe')).toHaveCount(0);
  await update.evaluate((fn) =>
    fn(
      '\n~~~\n~~~plantuml\n@startuml\nAlice -> Bob: hello\n@enduml\n~~~\n~~~vega-lite\n{"mark":"bar","data":{"values":[{"n":2}]},"encoding":{"y":{"field":"n","type":"quantitative"}}}\n~~~',
    ),
  );
  const png = page.getByRole('button', { name: 'PNG' });
  await expect(png).toHaveCount(3);
  for (let i = 0; i < 3; i++) {
    const saved = page.waitForEvent('download');
    await png.nth(i).click();
    expect((await saved).suggestedFilename()).toMatch(/\.png$/);
  }
  await page.getByRole('button', {name:'Expand', exact:true}).first().click();
  await page.getByRole('button', {name:'Source',exact:true}).first().click();
  await update.evaluate((fn) => fn('\nMore prose'));
  await expect(page.locator(':popover-open pre')).toContainText('flowchart');
  await page.keyboard.press('Escape');
  await update.evaluate((fn) =>
    fn('\n~~~vega-lite\n{"mark":"line","data":{"url":"https://example.com/x"}}\n~~~'),
  );
  await expect(page.locator('pre').last()).toContainText('example.com');
  await update.evaluate((fn) => fn('\n| Run | ms |\n| --- | --- |\n| A | 30 |'));
  const csv = page.waitForEvent('download');
  await page.getByRole('button', { name: 'CSV' }).click();
  expect(readFileSync(await (await csv).path(), 'utf8')).toBe('"Run","ms"\r\n"A","30"');
  expect(requests).toEqual([]);
});
