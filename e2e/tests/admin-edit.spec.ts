import { test, expect, type Page } from '@playwright/test';

import { openNewEntry } from './helpers';

// 保存されている内容を一覧から返す。編集した記事は先頭に来るので、最初のページに必ず入る。自動保存の完了は画面に出ないので、これで待つ。
async function savedEntry(page: Page, path: string) {
    const res = await page.request.get('/admin/api/entries');
    const { entries } = await res.json();
    return entries.find((e) => e.path === path);
}

test('admin edit: create, auto-save, publish and delete an entry', async ({ page }) => {
    page.on('dialog', (dialog) => dialog.accept());
    await openNewEntry(page);
    const path = new URL(page.url()).searchParams.get('path') as string;
    const title = `E2E の記事 ${path}`;

    // 入力するだけで保存される
    await page.locator('input[name="title"]').fill(title);
    await expect.poll(async () => (await savedEntry(page, path)).title).toBe(title);
    await page.locator('.cm-content').click();
    await page.keyboard.insertText('自動保存された**本文**です。');
    await expect
        .poll(async () => (await savedEntry(page, path)).body_preview)
        .toBe('自動保存された**本文**です。');

    await page.reload();
    await expect(page.locator('input[name="title"]')).toHaveValue(title);
    await expect(page.locator('.cm-content')).toContainText('自動保存された');

    // 公開するまでは見えない
    expect((await page.request.get(`/entry/${path}`)).status()).toBe(404);
    await page.locator('input[name="visibility"][value="public"]').click();
    await expect(page.getByRole('link', { name: 'View Public Page' })).toBeVisible();

    await page.goto(`/entry/${path}`);
    await expect(page.locator('h1.entry-title')).toHaveText(title);
    await expect(page.locator('strong', { hasText: '本文' })).toBeVisible();

    await page.goto(`/admin/entries/edit?path=${encodeURIComponent(path)}`);
    await page.getByRole('button', { name: 'Delete Entry' }).click();
    await page.waitForURL('/admin/entries/search');
    expect(await savedEntry(page, path)).toBeUndefined();
    expect((await page.request.get(`/entry/${path}`)).status()).toBe(404);
});
