export function SyncProblems({ problems }) {
    if (problems.length === 0) return null;

    return (
        <ul class="sync-problems" role="alert">
            {problems.map(({ path, name, message }) => (
                <li key={`${path ?? name}:${message}`}>
                    {path ? <a href={`/admin/entries/edit?path=${encodeURIComponent(path)}`}>{name}</a> : name}: {message}
                </li>
            ))}
        </ul>
    );
}
