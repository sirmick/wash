import { writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { test, expect } from '../fixtures/router';

// Simulate a TUI's startup probes. Read up to the final cursor-position
// reply, then wait for a keystroke. Any bytes ahead of it came from replay.
// Keeping the reader in raw mode catches even replies Bash would swallow.
for (const recovery of ['reconnect', 'reload']) {
  test(`terminal ${recovery} renders old queries without answering them again`, async ({ page, router }) => {
    const script = join(router.xdgStateHome, 'probe.sh');
    writeFileSync(script, String.raw`
      saved=$(stty -g)
      trap 'stty "$saved"' EXIT
      stty raw -echo
      probe() {
        printf '\033[?1004h\033[?1004l\033[8$p\033[?1007$p\033[c\033[>c\033P$qm\033\\'
        printf '\033]4;0;?\007\033]10;?\007\033]11;?\007\033[6n'
        IFS= read -r -t 10 -d R reply && [[ $reply == *'1007;0$y'*'1;2c'*'4;0;rgb:'*'10;rgb:'*'11;rgb:'* ]]
      }
      probe || exit 1
      printf 'probes-ok\r\n'
      IFS= read -r -t 15 -d X extra || exit 1
      if [[ -n $extra ]]; then printf 'replay-leaked %q\r\n' "$extra"; exit 1; fi
      probe && printf 'live-ok\r\n'
    `);
    await page.goto(router.url);
    await page.locator('button[title="Apps"]').click();
    await page.locator('[data-testid="start-menu"]').getByRole('button', { name: 'Terminal', exact: true }).click();
    const term = page.locator('wash-app-term');
    await expect(term).toContainText(/\$|#|>/);
    await term.click();
    await page.keyboard.type(`bash ${script}`);
    await page.keyboard.press('Enter');
    await expect(term).toContainText('probes-ok');

    if (recovery === 'reload') {
      await page.reload();
    } else {
      // Remove the marker locally so only the incoming snapshot can restore it.
      await page.getByTestId('term-host').evaluate((el: any) => el.__washTerm.clear());
      await expect(term).not.toContainText('probes-ok');
      await page.evaluate(() => (window as any).__washDropSocket());
    }
    await expect(term).toContainText('probes-ok');
    await term.click();
    await page.keyboard.type('X');
    await expect(term).toContainText(/live-ok|replay-leaked/);
    await expect(term).toContainText('live-ok', { timeout: 1000 });
  });
}
