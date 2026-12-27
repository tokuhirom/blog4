import { expect, test } from '@playwright/test';

// 新規エントリ (タイトル未編集) の本文に "# タイトル" で始まる markdown を貼り付けると、
// 見出しがタイトル欄に移り、本文からは取り除かれることを検証する。

async function openNewEntry(page) {
    await page.goto('/admin/login');
    await page.fill('input[name="username"]', 'admin');
    await page.fill('input[name="password"]', 'password');
    await page.click('button[type="submit"]');
    await page.waitForURL('/admin/entries/search');
    // path とタイトルが秒単位なので、同じ秒に作成が重なると失敗する。その場合は作り直す
    await expect(async () => {
        await page.click('.btn-new-entry', { timeout: 1000 });
        await page.waitForURL(/\/admin\/entries\/edit/, { timeout: 3000 });
    }).toPass();
    await expect(page.locator('.title-input')).toHaveValue(/^\d{14}$/);
}

async function paste(page, text) {
    await page.locator('.cm-content').evaluate((el, value) => {
        const clipboardData = new DataTransfer();
        clipboardData.setData('text/plain', value);
        el.dispatchEvent(
            new ClipboardEvent('paste', { clipboardData, bubbles: true, cancelable: true }),
        );
    }, text);
}

const bodyText = (page) =>
    page.locator('.cm-line').evaluateAll((els) => els.map((el) => el.textContent).join('\n'));

test('admin paste: leading heading becomes the title and is saved', async ({ page }) => {
    await openNewEntry(page);
    const title = `貼り付けテスト ${Date.now()}`;
    const titleSaved = page.waitForResponse((r) => r.url().includes('/api/entries/title'));
    const bodySaved = page.waitForResponse((r) => r.url().includes('/api/entries/body'));

    await paste(page, `# ${title}\r\n\r\n本文です\r\n\r\n## 見出し`);

    await expect(page.locator('.title-input')).toHaveValue(title);
    expect(await bodyText(page)).toBe('本文です\n\n## 見出し');
    expect((await titleSaved).status()).toBe(200);
    expect((await bodySaved).status()).toBe(200);

    await page.reload();
    await expect(page.locator('.title-input')).toHaveValue(title);
    await expect.poll(() => bodyText(page)).toBe('本文です\n\n## 見出し');
});

test('admin paste: an edited title is kept', async ({ page }) => {
    await openNewEntry(page);
    const title = `編集済み ${Date.now()}`;
    await page.fill('.title-input', title);
    await paste(page, '# 別のタイトル\n\n本文');

    await expect.poll(() => bodyText(page)).toBe('# 別のタイトル\n\n本文');
    await expect(page.locator('.title-input')).toHaveValue(title);
});

test('admin paste: text without a leading h1 is pasted as is', async ({ page }) => {
    await openNewEntry(page);
    await paste(page, '## 小見出し\n\n本文');

    await expect.poll(() => bodyText(page)).toBe('## 小見出し\n\n本文');
    await expect(page.locator('.title-input')).toHaveValue(/^\d{14}$/);
});

test('admin paste: existing body is not treated as untitled paste', async ({ page }) => {
    await openNewEntry(page);
    await page.locator('.cm-content').pressSequentially('既存の本文 ');
    await paste(page, '# 見出し');

    await expect.poll(() => bodyText(page)).toBe('既存の本文 # 見出し');
    await expect(page.locator('.title-input')).toHaveValue(/^\d{14}$/);
});
