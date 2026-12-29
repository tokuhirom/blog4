// 入力中に検索結果を差し替える。検索と結果の HTML はサーバーが /search で作る。
(() => {
    const resultsEl = document.getElementById('search-results');
    const inputEl = document.querySelector('.search-input');

    let timer = null;
    let request = null;

    async function search() {
        // 遅れて届いた古い応答で、新しい結果を上書きしない
        request?.abort();
        const controller = new AbortController();
        request = controller;
        const url = `/search?${new URLSearchParams({ q: inputEl.value })}`;
        try {
            const res = await fetch(url, { signal: controller.signal });
            if (!res.ok) {
                throw new Error(`HTTP ${res.status}`);
            }
            const page = new DOMParser().parseFromString(await res.text(), 'text/html');
            if (controller.signal.aborted) {
                return;
            }
            resultsEl.replaceChildren(...page.getElementById('search-results').childNodes);
            // 記事を開いて戻ったときに、同じ結果を出す
            history.replaceState(null, '', url);
        } catch (err) {
            if (controller.signal.aborted) {
                return;
            }
            console.error(err);
            const div = document.createElement('div');
            div.className = 'search-result-info';
            div.textContent = 'Failed to search. Please try again.';
            resultsEl.replaceChildren(div);
        }
    }

    inputEl.addEventListener('input', () => {
        clearTimeout(timer);
        timer = setTimeout(search, 200);
    });
})();
