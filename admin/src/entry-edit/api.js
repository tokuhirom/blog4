const SAVE_TIMEOUT = 30000;

/**
 * Update one field of an entry
 * @param {'title' | 'body' | 'visibility'} field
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
