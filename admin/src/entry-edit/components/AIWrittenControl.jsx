export function AIWrittenControl({ aiWritten, onChange }) {
    return (
        <div class="control-panel">
            <label class="radio-label">
                <input
                    type="checkbox"
                    name="ai_written"
                    checked={aiWritten}
                    onChange={(e) => onChange(e.currentTarget.checked)}
                />
                <span>AI が書いた記事</span>
            </label>
        </div>
    );
}
