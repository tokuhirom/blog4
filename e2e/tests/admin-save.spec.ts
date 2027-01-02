import { expect, test } from '@playwright/test';
import { login, openNewEntry } from './helpers';

// 編集ページの保存が失敗したときに、書いた内容が失われないことを検証する。

// Service Worker を経由したリクエストは page.route で差し替えられない
test.use({ serviceWorkers: 'block' });

const BODY_API = '**/admin/api/entries/body?*';

const editor = (page) => page.locator('.cm-content');
const problem = (page) => page.locator('.save-problem');

const saved = (page, field) =>
    page.waitForResponse((r) => r.url().includes(`/api/entries/${field}`) && r.status() === 200);

async function type(page, text) {
    await editor(page).click();
    await page.keyboard.press('Control+End');
    await page.keyboard.type(text);
}

async function expectBodyAfterReload(page, body) {
    await page.reload();
    await expect(editor(page)).toHaveText(body);
}

test('admin save: body can be saved after publishing', async ({ page }) => {
    await openNewEntry(page);
    page.on('dialog', (dialog) => dialog.accept());

    // 保存を待たずに公開しても、書いた内容が先に保存される
    await type(page, 'published');
    const published = saved(page, 'visibility');
    await page.click('input[name="visibility"][value="public"]');
    await published;
    await expect(page.getByText('View Public Page')).toBeVisible();

    const bodySaved = saved(page, 'body');
    await type(page, ' fixed');
    await bodySaved;
    await expect(problem(page)).toHaveCount(0);
    await expectBodyAfterReload(page, 'published fixed');
});

test('admin save: a failed save is retried', async ({ page }) => {
    await openNewEntry(page);
    let failures = 0;
    await page.route(BODY_API, (route) => {
        if (failures++ < 2) return route.abort();
        return route.continue();
    });

    const bodySaved = saved(page, 'body');
    await type(page, 'retried');
    await expect(problem(page)).toContainText('再試行');
    await bodySaved;
    await expect(problem(page)).toHaveCount(0);
    await expectBodyAfterReload(page, 'retried');
});

test('admin save: a lost response is not treated as a conflict', async ({ page }) => {
    await openNewEntry(page);
    await page.waitForTimeout(1100);
    let lost = false;
    await page.route(BODY_API, async (route) => {
        if (lost) return route.continue();
        lost = true;
        await route.fetch();
        return route.abort();
    });

    await type(page, 'one');
    await expect(problem(page)).toContainText('再試行');
    await type(page, ' two');
    await expect(problem(page)).toHaveCount(0);
    await expectBodyAfterReload(page, 'one two');
});

test('admin save: edits are saved after logging in again', async ({ page, context }) => {
    await openNewEntry(page);
    await context.clearCookies();
    await type(page, 'kept');
    await expect(problem(page)).toContainText('ログイン');

    const bodySaved = saved(page, 'body');
    const loginTab = await context.newPage();
    await login(loginTab);
    await loginTab.close();
    await bodySaved;
    await expect(problem(page)).toHaveCount(0);
    await expectBodyAfterReload(page, 'kept');
});

test('admin save: a rejected title does not block the body', async ({ page }) => {
    await openNewEntry(page);
    await page.fill('.title-input', 'Docker Setup Guide');
    await expect(problem(page)).toContainText('同じタイトル');

    const bodySaved = saved(page, 'body');
    await type(page, 'body');
    await bodySaved;
    await expect(problem(page)).toContainText('同じタイトル');

    const titleSaved = saved(page, 'title');
    await page.fill('.title-input', `重複しないタイトル ${Date.now()}`);
    await titleSaved;
    await expect(problem(page)).toHaveCount(0);
});

test('admin save: an edit in another tab is not overwritten', async ({ page, context }) => {
    await openNewEntry(page);
    const other = await context.newPage();
    await other.goto(page.url());
    await other.waitForTimeout(1100);
    const otherSaved = saved(other, 'body');
    await type(other, 'other tab');
    await otherSaved;

    await type(page, 'this tab');
    await expect(problem(page)).toContainText('他のタブで更新されています');
    await expect(editor(page)).toHaveText('this tab');
    await expectBodyAfterReload(other, 'other tab');
});

test('admin save: leaving warns only while there are unsaved edits', async ({ page }) => {
    await openNewEntry(page);
    const dialogs = [];
    page.on('dialog', (dialog) => {
        dialogs.push(dialog.type());
        return dialog.dismiss();
    });

    await page.route(BODY_API, (route) => route.abort());
    await type(page, 'unsaved');
    await expect(problem(page)).toBeVisible();
    await page.getByRole('link', { name: 'Entries' }).click();
    await expect.poll(() => dialogs).toEqual(['beforeunload']);
    await expect(editor(page)).toHaveText('unsaved');

    await page.unroute(BODY_API);
    await expect(problem(page)).toHaveCount(0, { timeout: 15000 });
    await page.getByRole('link', { name: 'Entries' }).click();
    await page.waitForURL('/admin/entries/search');
    expect(dialogs).toEqual(['beforeunload']);
});

test('admin save: the AI-written mark is kept after reload', async ({ page }) => {
    await openNewEntry(page);
    const mark = page.getByLabel('AI が書いた記事');
    await expect(mark).not.toBeChecked();

    const marked = saved(page, 'ai_written');
    await mark.check();
    await marked;
    await page.reload();
    await expect(mark).toBeChecked();
});

test('admin save: the visibility stays as it was when the change is cancelled or fails', async ({ page }) => {
    await openNewEntry(page);
    const privateRadio = page.getByRole('radio', { name: 'Private' });
    const publicRadio = page.getByRole('radio', { name: 'Public' });
    await expect(privateRadio).toBeChecked();

    page.once('dialog', (dialog) => dialog.dismiss());
    await publicRadio.click();
    await expect(privateRadio).toBeChecked();

    await page.route('**/admin/api/entries/visibility?*', (route) => route.abort());
    page.on('dialog', (dialog) => dialog.accept());
    await publicRadio.click();
    await expect(page.getByText('Failed to update visibility')).toBeVisible();
    await expect(privateRadio).toBeChecked();

    // そのあとでも、やり直せば公開できる
    await page.unroute('**/admin/api/entries/visibility?*');
    await publicRadio.click();
    await expect(publicRadio).toBeChecked();
    await expect(page.getByText('View Public Page')).toBeVisible();
});
