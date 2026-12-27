// entry.title is varchar(300)
const MAX_TITLE_LENGTH = 300;

/**
 * Whether the title has not been given by the user yet: either blank, or still the
 * YYYYMMDDHHMMSS placeholder that NewEntryButton assigns.
 * @param {string} title
 * @returns {boolean}
 */
export function isPlaceholderTitle(title) {
    return /^(\d{14})?$/.test(title.trim());
}

/**
 * Split markdown that starts with a level-1 heading into the title and the remaining body.
 * @param {string} markdown
 * @returns {{ title: string, body: string } | null} null if there is no usable heading
 */
export function splitLeadingTitle(markdown) {
    const lines = markdown.replace(/^\uFEFF/, '').split(/\r\n?|\n/);
    const isNotBlank = (line) => line.trim() !== '';

    const headingIndex = lines.findIndex(isNotBlank);
    if (headingIndex === -1) return null;

    const match = lines[headingIndex].match(/^ {0,3}#[ \t]+(.+)$/);
    if (!match) return null;

    // "# Title #" is also a valid heading; the closing hashes are not part of the title.
    const title = match[1].replace(/(^|[ \t]+)#+[ \t]*$/, '').trim();
    if (title === '' || [...title].length > MAX_TITLE_LENGTH) return null;

    const rest = lines.slice(headingIndex + 1);
    const bodyIndex = rest.findIndex(isNotBlank);
    return { title, body: bodyIndex === -1 ? '' : rest.slice(bodyIndex).join('\n') };
}
