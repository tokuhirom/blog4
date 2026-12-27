import { useReducer, useCallback, useRef } from 'preact/hooks';
import { TitleInput } from './components/TitleInput.jsx';
import { BodyEditor } from './components/BodyEditor.jsx';
import { Sidebar } from './components/Sidebar.jsx';
import { useAutoSave } from './hooks/useAutoSave.js';
import * as api from './api.js';
import { isPlaceholderTitle, splitLeadingTitle } from './pasted-title.js';

function reducer(state, action) {
    switch (action.type) {
        case 'SET_TITLE':
            return { ...state, title: action.value };
        case 'SET_BODY':
            return { ...state, body: action.value };
        case 'SET_VISIBILITY':
            return { ...state, visibility: action.value };
        case 'SET_UPDATED_AT':
            return { ...state, updatedAt: action.value };
        case 'SET_FEEDBACK':
            return { ...state, feedback: action.value };
        case 'CLEAR_FEEDBACK':
            return { ...state, feedback: null };
        default:
            return state;
    }
}

export function App({ initData }) {
    const [state, dispatch] = useReducer(reducer, {
        title: initData.title,
        body: initData.body,
        visibility: initData.visibility,
        updatedAt: initData.updated_at,
        feedback: null,
    });

    const updatedAtRef = useRef(state.updatedAt);
    const feedbackTimerRef = useRef(null);
    const saveQueueRef = useRef(Promise.resolve());
    const titleRef = useRef(state.title);
    titleRef.current = state.title;

    const showFeedback = useCallback((feedback) => {
        dispatch({ type: 'SET_FEEDBACK', value: feedback });
        if (feedbackTimerRef.current) clearTimeout(feedbackTimerRef.current);
        const delay = feedback.type === 'error' ? 5000 : 3000;
        feedbackTimerRef.current = setTimeout(() => {
            dispatch({ type: 'CLEAR_FEEDBACK' });
        }, delay);
    }, []);

    const reportFeedback = useCallback((feedback) => {
        if (feedback.type === 'error') {
            showFeedback(feedback);
            return;
        }
        if (feedback.message) {
            console.log(feedback.message);
        }
    }, [showFeedback]);

    const handleApiResponse = useCallback((data) => {
        if (data.error) {
            showFeedback({ type: 'error', message: data.error });
            return false;
        }
        if (data.updated_at) {
            updatedAtRef.current = data.updated_at;
            dispatch({ type: 'SET_UPDATED_AT', value: data.updated_at });
        }
        if (data.message) {
            console.log(data.message);
        }
        return true;
    }, [showFeedback]);

    // Each save must send the updated_at returned by the previous one, so title and body saves
    // must not overlap. Otherwise the later one is rejected as a conflict.
    const enqueueSave = useCallback((save) => {
        saveQueueRef.current = saveQueueRef.current.then(save);
    }, []);

    const saveTitle = useCallback((title) => enqueueSave(async () => {
        try {
            const data = await api.updateTitle(initData.path, title, updatedAtRef.current);
            handleApiResponse(data);
        } catch (err) {
            showFeedback({ type: 'error', message: `Failed to save title: ${err.message}` });
        }
    }), [initData.path, enqueueSave, handleApiResponse, showFeedback]);

    const saveBody = useCallback((body) => enqueueSave(async () => {
        try {
            const data = await api.updateBody(initData.path, body, updatedAtRef.current);
            handleApiResponse(data);
        } catch (err) {
            showFeedback({ type: 'error', message: `Failed to save body: ${err.message}` });
        }
    }), [initData.path, enqueueSave, handleApiResponse, showFeedback]);

    const debouncedSaveTitle = useAutoSave(saveTitle, 500);
    const debouncedSaveBody = useAutoSave(saveBody, 800);

    const handleTitleChange = useCallback((title) => {
        dispatch({ type: 'SET_TITLE', value: title });
        debouncedSaveTitle(title);
    }, [debouncedSaveTitle]);

    const handleBodyChange = useCallback((body) => {
        dispatch({ type: 'SET_BODY', value: body });
        debouncedSaveBody(body);
    }, [debouncedSaveBody]);

    // Markdown pasted into an untitled entry usually starts with "# Title": move it to the title.
    const handleFullPaste = useCallback((text) => {
        if (!isPlaceholderTitle(titleRef.current)) return null;
        const split = splitLeadingTitle(text);
        if (!split) return null;
        handleTitleChange(split.title);
        return split.body;
    }, [handleTitleChange]);

    const handleVisibilityChange = useCallback(async (visibility) => {
        try {
            const data = await api.updateVisibility(initData.path, visibility);
            if (handleApiResponse(data)) {
                dispatch({ type: 'SET_VISIBILITY', value: visibility });
            }
        } catch (err) {
            showFeedback({ type: 'error', message: `Failed to update visibility: ${err.message}` });
        }
    }, [initData.path, handleApiResponse, showFeedback]);

    const handleDelete = useCallback(async () => {
        try {
            const data = await api.deleteEntry(initData.path);
            if (data.redirect) {
                window.location.href = data.redirect;
            } else if (data.error) {
                showFeedback({ type: 'error', message: data.error });
            }
        } catch (err) {
            showFeedback({ type: 'error', message: `Failed to delete entry: ${err.message}` });
        }
    }, [initData.path, showFeedback]);

    const handleRegenerateImage = useCallback(async () => {
        try {
            const data = await api.regenerateImage(initData.path);
            handleApiResponse(data);
        } catch (err) {
            showFeedback({ type: 'error', message: `Failed to regenerate image: ${err.message}` });
        }
    }, [initData.path, handleApiResponse, showFeedback]);

    return (
        <div class="edit-container">
            <div class="edit-main">
                <TitleInput value={state.title} onChange={handleTitleChange} />
                <BodyEditor
                    initialBody={initData.body}
                    currentBody={state.body}
                    onBodyChange={handleBodyChange}
                    onFullPaste={handleFullPaste}
                    onFeedback={reportFeedback}
                />
            </div>
            <Sidebar
                feedback={state.feedback}
                visibility={state.visibility}
                path={initData.path}
                onVisibilityChange={handleVisibilityChange}
                onDelete={handleDelete}
                onRegenerateImage={handleRegenerateImage}
            />
        </div>
    );
}
