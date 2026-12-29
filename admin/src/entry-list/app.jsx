import { useEffect, useState } from 'preact/hooks';
import { fetchSyncProblems } from './api.js';
import { EntryGrid } from './components/EntryGrid.jsx';
import { LoadMore } from './components/LoadMore.jsx';
import { NewEntryButton } from './components/NewEntryButton.jsx';
import { SearchBox } from './components/SearchBox.jsx';
import { SyncProblems } from './components/SyncProblems.jsx';
import { useEntryList } from './useEntryList.js';

export function App({ initialList }) {
    const { entries, has_more, status, setQuery, loadMore } = useEntryList(initialList);
    const [problems, setProblems] = useState([]);

    useEffect(() => {
        fetchSyncProblems()
            .then(setProblems)
            .catch((err) => console.error('Failed to get sync problems', err));
    }, []);

    return (
        <>
            <div class="search-and-actions">
                <SearchBox onSearch={setQuery} />
                <NewEntryButton />
            </div>
            <SyncProblems problems={problems} />
            <EntryGrid entries={entries} />
            {status === 'loading' && <p class="entry-list-status">Loading...</p>}
            {status === 'error' && (
                <p class="entry-list-status">
                    Failed to load entries.{' '}
                    <button type="button" onClick={loadMore}>
                        Retry
                    </button>
                </p>
            )}
            {status === 'ready' && has_more && <LoadMore onLoad={loadMore} />}
        </>
    );
}
