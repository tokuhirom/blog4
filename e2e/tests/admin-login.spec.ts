import { expect, test } from '@playwright/test';
import { login } from './helpers';

test('ログイン済みなら、ほかのサイトのリンクから管理画面を開ける', async ({ page }) => {
    await login(page);

    await page.route('http://other.example/', (route) =>
        route.fulfill({
            contentType: 'text/html',
            body: '<a href="http://localhost:8181/admin/entries/search">admin</a>',
        }),
    );
    await page.goto('http://other.example/');
    await page.click('a');
    await expect(page).toHaveURL('/admin/entries/search');
});

test('ログイン済みなら、ログイン画面から記事一覧に移る', async ({ page }) => {
    await login(page);
    await page.goto('/admin/login');
    await expect(page).toHaveURL('/admin/entries/search');
});
