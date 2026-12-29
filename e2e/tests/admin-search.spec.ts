import { test, expect } from '@playwright/test';

async function login(page) {
    await page.goto('/admin/login');
    await page.fill('input[name="username"]', 'admin');
    await page.fill('input[name="password"]', 'password');
    await page.click('button[type="submit"]');
    await page.waitForURL('/admin/entries/search');
}

// admin の一覧は最初の 1 ページが HTML に埋め込まれ、検索と続きは /admin/api/entries から取得する。

test('admin search: filtering by keyword', async ({ page }) => {
    await login(page);
    await expect(page).toHaveTitle(/Admin - Entry List/);
    await expect(page.locator('.entry-grid')).toBeVisible();

    await page.locator('input[placeholder="Search entries..."]').fill('Docker');
    await expect(page.locator('.entry-card:has-text("Docker Setup Guide")')).toBeVisible();
    await expect(page.locator('.entry-card:has-text("Private Draft Example")')).toHaveCount(0);
});

test('admin search: includes private entries', async ({ page }) => {
    await login(page);
    await expect(page.locator('.entry-grid')).toBeVisible();

    // public 検索と異なり、admin は private エントリも対象になる
    await page.locator('input[placeholder="Search entries..."]').fill('Private Draft');
    await expect(page.locator('.entry-card:has-text("Private Draft Example")')).toBeVisible();
});

test('admin search: Japanese keyword', async ({ page }) => {
    await login(page);
    await expect(page.locator('.entry-grid')).toBeVisible();

    await page.locator('input[placeholder="Search entries..."]').fill('日本語');
    await expect(page.locator('.entry-card:has-text("日本語コンテンツのサンプル")')).toBeVisible();
});

test('admin list: loads the next page on scroll, and retries after a failure', async ({ page }) => {
    // サンプル記事は 1 ページに収まるので、続きがあるように見せる
    const card = (n) => ({ path: `p${n}`, title: `Paged ${n}`, body_preview: '', visibility: 'private', image_url: '' });
    let failNext = true;
    await page.route('**/admin/api/entries?*', async (route) => {
        const offset = Number(new URL(route.request().url()).searchParams.get('offset'));
        if (offset > 0 && failNext) {
            failNext = false;
            return route.fulfill({ status: 500 });
        }
        const entries = Array.from({ length: offset > 0 ? 1 : 60 }, (_, i) => card(offset + i));
        return route.fulfill({ json: { entries, has_more: offset === 0 } });
    });

    await login(page);
    await page.locator('input[placeholder="Search entries..."]').fill('Paged');
    await expect(page.locator('.entry-card')).toHaveCount(60);
    await page.locator('.entry-card').last().scrollIntoViewIfNeeded();
    await page.getByRole('button', { name: 'Retry' }).click();
    await expect(page.locator('.entry-card')).toHaveCount(61);
});
