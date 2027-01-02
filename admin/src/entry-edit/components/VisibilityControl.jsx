export function VisibilityControl({ visibility, onVisibilityChange }) {
    const handleClick = (event, newVisibility) => {
        // The browser selects the radio before asking. Undo that, so that the selection only
        // moves once the change is saved, and stays put if it is cancelled or fails.
        event.preventDefault();
        if (newVisibility === visibility) return;
        const msg = `Change visibility to ${newVisibility}?`;
        if (!confirm(msg)) return;
        onVisibilityChange(newVisibility);
    };

    return (
        <div class="control-panel">
            <h3>Visibility</h3>
            <div class="visibility-control">
                <label class="radio-label">
                    <input
                        type="radio"
                        name="visibility"
                        value="private"
                        checked={visibility === 'private'}
                        onClick={(e) => handleClick(e, 'private')}
                    />
                    <span>Private</span>
                </label>
                <label class="radio-label">
                    <input
                        type="radio"
                        name="visibility"
                        value="public"
                        checked={visibility === 'public'}
                        onClick={(e) => handleClick(e, 'public')}
                    />
                    <span>Public</span>
                </label>
            </div>
        </div>
    );
}
