import { putEntry } from './api.js';

const SAVE_DELAY = 800;
const RETRY_DELAYS = [2000, 4000, 8000, 16000, 30000];

// The server refused the value itself, so sending it again cannot help
const REJECTED = [400, 413, 422];
// The entry was changed elsewhere or deleted, so nothing can be saved from this page any more
const STOPPED = [404, 409];

/**
 * Saves title and body edits in the background, retrying until they reach the server.
 *
 * Every save must send the updated_at returned by the previous one, so all requests go through
 * one queue. When a request fails without a clear answer, the server may still have applied it.
 * That same value is sent again before anything newer, because the server accepts a repeated
 * value but reports a newer one as a conflict.
 */
export class EntrySaver {
    #path;
    #updatedAt;
    #saved;
    #onProblem;
    #pending = new Map();
    #rejected = new Map();
    #attempt = null;
    #failures = 0;
    #stopped = false;
    #timer = null;
    #queue = Promise.resolve();

    /**
     * @param {{path: string, title: string, body: string, updated_at: string}} entry
     * @param {(problem: {type: string, message?: string} | null) => void} onProblem - Called
     *   with the reason edits are not being saved, or null once saving works
     */
    constructor(entry, onProblem) {
        this.#path = entry.path;
        this.#updatedAt = entry.updated_at;
        this.#saved = { title: entry.title, body: entry.body };
        this.#onProblem = onProblem;
    }

    hasUnsavedChanges() {
        return this.#attempt !== null || this.#pending.size > 0;
    }

    /** @param {'title' | 'body'} field */
    change(field, value) {
        if (this.#rejected.delete(field)) this.#reportRejected();
        if (this.#attempt?.field !== field && this.#saved[field] === value) {
            this.#pending.delete(field);
            return;
        }
        this.#pending.set(field, value);
        this.#schedule(SAVE_DELAY);
    }

    /** @returns {Promise<unknown>} settles when nothing more can be saved for now */
    saveNow() {
        if (!this.hasUnsavedChanges()) return this.#queue;
        return this.#enqueue(() => this.#drain());
    }

    /**
     * Saves pending edits first, so that what gets published is what the editor shows.
     * @param {'visibility' | 'ai_written'} field
     */
    updateSetting(field, value) {
        return this.#enqueue(async () => {
            if (!(await this.#drain())) {
                return { error: '保存できていない変更があるため、設定を変更していません。' };
            }
            const { status, data } = await putEntry(this.#path, field, value, this.#updatedAt);
            if (STOPPED.includes(status)) this.#stop(data.error);
            if (data.updated_at) this.#updatedAt = data.updated_at;
            return data;
        });
    }

    /** Forgets unsaved edits. Used after the entry is deleted. */
    discard() {
        this.#stopped = true;
        this.#attempt = null;
        this.#pending.clear();
        clearTimeout(this.#timer);
    }

    #stop(message) {
        this.#stopped = true;
        this.#onProblem({ type: 'stopped', message });
    }

    #schedule(delay) {
        clearTimeout(this.#timer);
        this.#timer = setTimeout(() => this.saveNow(), delay);
    }

    #enqueue(task) {
        const result = this.#queue.then(task);
        this.#queue = result.catch(() => {});
        return result;
    }

    #takeNext() {
        for (const [field, value] of this.#pending) {
            if (this.#rejected.has(field)) continue;
            this.#pending.delete(field);
            return { field, value };
        }
        return null;
    }

    /** @returns {Promise<boolean>} whether every edit is saved */
    async #drain() {
        while (!this.#stopped) {
            this.#attempt ??= this.#takeNext();
            if (!this.#attempt) break;
            const { field, value } = this.#attempt;
            const { status, data } = await this.#send(field, value);
            // Discarded while the request was running
            if (!this.#attempt) return false;

            if (data.ok) {
                this.#updatedAt = data.updated_at;
                this.#saved[field] = value;
                if (this.#pending.get(field) === value) this.#pending.delete(field);
            } else if (REJECTED.includes(status)) {
                // Keep it as unsaved until it is edited, but let the other field be saved
                if (!this.#pending.has(field)) {
                    this.#pending.set(field, value);
                    this.#rejected.set(field, data.error);
                }
            } else if (STOPPED.includes(status)) {
                this.#stop(data.error);
                return false;
            } else {
                const delay = RETRY_DELAYS[Math.min(this.#failures, RETRY_DELAYS.length - 1)];
                this.#failures++;
                this.#onProblem({ type: status === 401 ? 'login' : 'retry' });
                this.#schedule(delay);
                return false;
            }
            this.#attempt = null;
            this.#failures = 0;
            this.#reportRejected();
        }
        return !this.hasUnsavedChanges();
    }

    async #send(field, value) {
        try {
            return await putEntry(this.#path, field, value, this.#updatedAt);
        } catch (err) {
            console.error(`Failed to save ${field}`, err);
            return { status: 0, data: {} };
        }
    }

    #reportRejected() {
        const [message] = this.#rejected.values();
        this.#onProblem(message ? { type: 'rejected', message } : null);
    }
}
