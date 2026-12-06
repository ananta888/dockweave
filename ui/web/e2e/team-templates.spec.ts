import { test, expect } from '@playwright/test';

// Live test: creates a real team from a template (DockWeave agents + Paperclip
// company). Opt-in with TEAM_E2E=1 because it changes the installation.
// The token comes from the environment (`set -a; . ~/.config/dockweave/web.env; set +a`);
// never hard-code one, this repository is public.
//
//   TEAM_TEMPLATE   template name as shown in the list (default "Lokales Team mit Inkling (3)")
//   TEAM_PREFIX     agent name prefix (must not exist yet)
//   TEAM_WORKSPACE  registered workspace name (optional)
//   TEAM_SELECTS    role table cells "row:column=value,..." (e.g. "2:2=rw": reviewer may write)
const TOKEN = process.env.DOCKWEAVE_WEB_TOKEN ?? '';
const ENABLED = process.env.TEAM_E2E === '1';

test('create a team from a template', async ({ page }) => {
  test.skip(!ENABLED, 'set TEAM_E2E=1 to create a real team');
  if (!TOKEN) throw new Error('DOCKWEAVE_WEB_TOKEN is not set; source ~/.config/dockweave/web.env');
  test.setTimeout(15 * 60 * 1000);
  const template = process.env.TEAM_TEMPLATE ?? 'Lokales Team mit Inkling (3)';
  const prefix = process.env.TEAM_PREFIX ?? '';
  if (!prefix) throw new Error('TEAM_PREFIX is required');

  await page.context().addCookies([{ name: 'dockweave_web', value: TOKEN, url: 'http://127.0.0.1:8790' }]);
  await page.goto('http://127.0.0.1:8790/');
  await page.getByRole('button', { name: 'Integrations', exact: true }).click();
  await page.getByRole('button', { name: 'Teams (Vorlagen)' }).click();
  await page.locator('.tpl', { hasText: template }).click();
  await page.locator('input[name=prefix]').fill(prefix);

  const ws = process.env.TEAM_WORKSPACE;
  if (ws) {
    const sel = page.locator('select[name=workspace]');
    const label = (await sel.locator('option').allInnerTexts()).find(t => t.startsWith(ws + ' '));
    if (!label) throw new Error(`workspace ${ws} is not registered`);
    await sel.selectOption({ label });
  }
  for (const kv of (process.env.TEAM_SELECTS ?? '').split(',').filter(Boolean)) {
    const [pos, value] = kv.split('=');
    const [row, col] = pos.split(':').map(Number);
    await page.locator('.roles .role:not(.head-row)').nth(row).locator('select').nth(col).selectOption(value);
  }

  await page.getByRole('button', { name: /Team anlegen/ }).click();
  await page.getByRole('button', { name: 'Test-Task senden' }).waitFor({ timeout: 14 * 60 * 1000 });
  const steps = await page.locator('.step').allInnerTexts();
  console.log(steps.map(s => s.replace(/\s+/g, ' ')).join('\n'));
  expect(steps.filter(s => s.trim().startsWith('✕')), 'failed steps').toEqual([]);
});
