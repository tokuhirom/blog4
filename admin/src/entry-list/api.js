/** One page of the entry list: { entries, has_more }. */
export async function fetchEntries(query, offset, signal) {
    const params = new URLSearchParams({ q: query, offset });
    const res = await fetch(`/admin/api/entries?${params}`, { signal });
    if (!res.ok) throw new Error('Failed to fetch entries');
    return res.json();
}

export async function createEntry(title) {
    const res = await fetch('/admin/api/entries/create', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ title }),
    });
    if (!res.ok) throw new Error('Failed to create entry');
    return res.json();
}

/**
 * Entries that did not reach GitHub or could not be read from it.
 * Empty when the entries are not on GitHub, where the API does not exist.
 */
export async function fetchSyncProblems() {
    const res = await fetch('/admin/api/sync-problems');
    return res.ok ? res.json() : [];
}
