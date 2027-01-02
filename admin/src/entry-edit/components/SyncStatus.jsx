import { useCallback, useEffect, useState } from 'preact/hooks';
import { fetchSyncStatus } from '../api.js';

const POLL_INTERVAL = 5000;

function describe({ state, message }) {
    switch (state) {
        case 'synced':
            return 'GitHub に同期済み';
        case 'pending':
            return '保存済み。まもなく GitHub に同期します';
        case 'retrying':
            return `保存済み。GitHub に同期できないため、自動で再試行しています (${message})`;
        default:
            return `保存済みですが、GitHub に同期できません。${message}`;
    }
}

function Conflict({ status, onResolve }) {
    const [busy, setBusy] = useState(false);
    const resolve = async (keep) => {
        setBusy(true);
        try {
            await onResolve(keep);
        } finally {
            setBusy(false);
        }
    };

    return (
        <div class="sync-conflict" role="alert">
            <p>{status.message} どちらを残すか選んでください。選ばなかった内容は消えます。</p>
            {status.remote && (
                <details>
                    <summary>GitHub 側の内容を見る</summary>
                    <p>{status.remote.title}</p>
                    <textarea readOnly rows={12} value={status.remote.body} aria-label="GitHub 側の本文" />
                </details>
            )}
            <div class="sync-conflict-actions">
                <button type="button" class="btn btn-secondary" disabled={busy} onClick={() => resolve('draft')}>
                    この画面の内容を残す
                </button>
                <button type="button" class="btn btn-secondary" disabled={busy} onClick={() => resolve('remote')}>
                    GitHub 側の内容に戻す
                </button>
            </div>
        </div>
    );
}

/** Shows whether saved edits have reached GitHub, links to the file there, and lets the user settle conflicts. */
export function SyncStatus({ path, onResolve }) {
    const [status, setStatus] = useState(null);

    const refresh = useCallback(async () => {
        if (document.visibilityState === 'hidden') return;
        try {
            setStatus(await fetchSyncStatus(path));
        } catch (err) {
            // SaveProblem already reports an expired login or an unreachable server
            console.error('Failed to get sync status', err);
        }
    }, [path]);

    useEffect(() => {
        refresh();
        const timer = setInterval(refresh, POLL_INTERVAL);
        return () => clearInterval(timer);
    }, [refresh]);

    if (!status) return null;
    const handleResolve = async (keep) => {
        if (await onResolve(keep)) await refresh();
    };
    return (
        <div class="sync-row">
            {status.state === 'conflict' ? (
                <Conflict status={status} onResolve={handleResolve} />
            ) : (
                <p class={`sync-status sync-status-${status.state}`} role="status">
                    {describe(status)}
                </p>
            )}
            {status.file_url && (
                <a class="github-link" href={status.file_url} target="_blank" rel="noopener">
                    GitHub で開く
                </a>
            )}
        </div>
    );
}
