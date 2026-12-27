import { expect } from '@playwright/test';

export async function login(page) {
    await page.goto('/admin/login');
    await page.fill('input[name="username"]', 'admin');
    await page.fill('input[name="password"]', 'password');
    await page.click('button[type="submit"]');
    await page.waitForURL('/admin/entries/search');
}

export async function openNewEntry(page) {
    await login(page);
    // path とタイトルが秒単位なので、同じ秒に作成が重なると失敗する。その場合は作り直す
    await expect(async () => {
        await page.click('.btn-new-entry', { timeout: 1000 });
        await page.waitForURL(/\/admin\/entries\/edit/, { timeout: 3000 });
    }).toPass();
    await expect(page.locator('.title-input')).toHaveValue(/^\d{14}$/);
}
