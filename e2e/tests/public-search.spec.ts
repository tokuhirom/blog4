import { test, expect } from '@playwright/test';

// サーバーが検索した結果を /search が返し、入力中は search.js が結果を差し替える。

test('public search: initial query from URL renders matching entry', async ({ page }) => {
    await page.goto('/search?q=Docker');
    await expect(page.locator('.entry-title', { hasText: 'Docker Setup Guide' })).toBeVisible();
});

test('public search: incremental search works for Japanese keywords', async ({ page }) => {
    await page.goto('/search');
    await expect(page.locator('#search-results')).toContainText('Enter keywords');
    await page.locator('.search-input').fill('日本語');
    await expect(
        page.locator('.entry-title', { hasText: '日本語コンテンツのサンプル' }),
    ).toBeVisible();
});

test('public search: AND of multiple terms narrows results', async ({ page }) => {
    await page.goto('/search');
    await expect(page.locator('#search-results')).toContainText('Enter keywords');
    const input = page.locator('.search-input');
    await input.fill('Docker Setup');
    await expect(page.locator('.entry-title', { hasText: 'Docker Setup Guide' })).toBeVisible();
    // 無関係な語を AND で足すと結果が消える
    await input.fill('Docker zzzznotfound');
    await expect(page.locator('#search-results')).toContainText('No results found');
});

test('public search: private entries are not searchable', async ({ page }) => {
    await page.goto('/search');
    await expect(page.locator('#search-results')).toContainText('Enter keywords');
    await page.locator('.search-input').fill('Private Draft Example');
    await expect(page.locator('#search-results')).toContainText('No results found');
    await expect(page.getByText('Private Draft Example')).toHaveCount(0);
});

test('public search: going back from an entry keeps the results', async ({ page }) => {
    await page.goto('/search');
    await page.locator('.search-input').fill('Docker Setup');
    await page.locator('.entry-title', { hasText: 'Docker Setup Guide' }).click();
    await expect(page.locator('h1.entry-title')).toHaveText('Docker Setup Guide');
    await page.goBack();
    await expect(page.locator('.entry-title', { hasText: 'Docker Setup Guide' })).toBeVisible();
    await expect(page.locator('.search-input')).toHaveValue('Docker Setup');
});
