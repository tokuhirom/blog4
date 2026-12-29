import { useCallback, useEffect, useRef, useState } from 'preact/hooks';
import { fetchEntries } from './api.js';

const SEARCH_DELAY_MS = 200;

/**
 * The entry list, searched and paged by the server.
 * initial is the first page without a query, which the server embeds in the HTML.
 */
export function useEntryList(initial) {
    const [query, setQuery] = useState('');
    const [list, setList] = useState(initial);
    const [status, setStatus] = useState('ready'); // 'ready' | 'loading' | 'error'
    const request = useRef(null);
    const isFirstRun = useRef(true);

    // Only the latest request counts: a slow answer must not replace a newer one.
    const load = useCallback(async (q, shown) => {
        request.current?.abort();
        const controller = new AbortController();
        request.current = controller;
        setStatus('loading');
        try {
            const page = await fetchEntries(q, shown.length, controller.signal);
            if (controller.signal.aborted) return;
            // Entries shift between pages when one is edited meanwhile, so one may come twice.
            const paths = new Set(shown.map((e) => e.path));
            setList({
                entries: [...shown, ...page.entries.filter((e) => !paths.has(e.path))],
                has_more: page.has_more,
            });
            setStatus('ready');
        } catch (err) {
            if (controller.signal.aborted) return;
            console.error('Failed to load entries', err);
            // Leaves only what belongs to this query, so that loadMore retries this request.
            setList({ entries: shown, has_more: true });
            setStatus('error');
        }
    }, []);

    useEffect(() => {
        if (isFirstRun.current) {
            isFirstRun.current = false;
            return undefined;
        }
        // Drop a page of the previous query that is still on its way.
        request.current?.abort();
        setStatus('loading');
        const timer = setTimeout(() => load(query, []), SEARCH_DELAY_MS);
        return () => clearTimeout(timer);
    }, [query, load]);

    const loadMore = useCallback(() => load(query, list.entries), [load, query, list]);

    return { ...list, status, setQuery, loadMore };
}
