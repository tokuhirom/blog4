const SAVE_TIMEOUT = 30000;

/**
 * Update one field of an entry
 * @param {'title' | 'body' | 'visibility' | 'ai_written'} field
 * @param {string} updatedAt - updated_at returned by the previous update
 */
export async function putEntry(path, field, value, updatedAt) {
    const res = await fetch(`/admin/api/entries/${field}?path=${encodeURIComponent(path)}`, {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ [field]: value, updated_at: updatedAt }),
        signal: AbortSignal.timeout(SAVE_TIMEOUT),
    });
    // Errors from a proxy in front of the server are not JSON
    const data = await res.json().catch(() => ({ error: `HTTP ${res.status}` }));
    return { status: res.status, data };
}

export async function deleteEntry(path) {
    const res = await fetch(`/admin/api/entries/delete?path=${encodeURIComponent(path)}`, {
        method: 'DELETE',
    });
    return res.json();
}

export async function regenerateImage(path) {
    const res = await fetch(`/admin/api/entries/image/regenerate?path=${encodeURIComponent(path)}`, {
        method: 'POST',
    });
    return res.json();
}

export async function previewMarkdown(body) {
    const res = await fetch('/admin/api/entries/preview', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ body }),
    });
    return res.json();
}

export async function uploadImage(file) {
    const formData = new FormData();
    formData.append('file', file);
    const res = await fetch('/admin/api/entries/upload', {
        method: 'POST',
        body: formData,
    });
    return res.json();
}

/** @returns {Promise<{state: string, message?: string, remote?: {title: string, body: string}, file_url?: string}>} */
export async function fetchSyncStatus(path) {
    const res = await fetch(`/admin/api/entries/sync?path=${encodeURIComponent(path)}`);
    if (!res.ok) throw new Error(`HTTP ${res.status}`);
    return res.json();
}

/**
 * Asks the server to commit saved edits now. Used while the page is being closed, so delivery is
 * not certain; the server commits by itself a minute after the last edit anyway.
 */
export function commitNow(path) {
    navigator.sendBeacon(`/admin/api/entries/sync?path=${encodeURIComponent(path)}`);
}

/** @param {'draft' | 'remote'} keep */
export async function resolveConflict(path, keep) {
    const res = await fetch(`/admin/api/entries/resolve?path=${encodeURIComponent(path)}`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ keep }),
    });
    return res.json();
}
