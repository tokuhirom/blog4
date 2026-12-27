import { test, expect, type Page } from '@playwright/test';

async function login(page: Page) {
    await page.goto('/admin/login');
    await page.fill('input[name="username"]', 'admin');
    await page.fill('input[name="password"]', 'password');
    await page.click('button[type="submit"]');
    await page.waitForURL('/admin/entries/search');
}

// DB に保存されている内容を返す。自動保存の完了は画面に出ないので、これで待つ。
async function savedEntry(page: Page, path: string) {
    const res = await page.request.get('/admin/api/entries');
    const entries = await res.json();
    return entries.find((e) => e.path === path);
}

test('admin edit: create, auto-save, publish and delete an entry', async ({ page }) => {
    page.on('dialog', (dialog) => dialog.accept());
    await login(page);

    // path が秒単位なので、他のテストと同じ秒に作成すると失敗する。その場合は作り直す
    await expect(async () => {
        await page.goto('/admin/entries/search');
        await page.getByRole('button', { name: 'New Entry' }).click({ timeout: 1000 });
        await page.waitForURL(/\/admin\/entries\/edit\?path=/, { timeout: 3000 });
    }).toPass();
    const path = new URL(page.url()).searchParams.get('path') as string;
    const title = `E2E の記事 ${path}`;

    // 入力するだけで保存される
    await page.locator('input[name="title"]').fill(title);
    await expect.poll(async () => (await savedEntry(page, path)).title).toBe(title);
    await page.locator('.cm-content').click();
    await page.keyboard.insertText('自動保存された**本文**です。');
    await expect
        .poll(async () => (await savedEntry(page, path)).body)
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
