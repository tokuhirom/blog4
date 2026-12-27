import { useReducer, useCallback, useEffect, useRef, useState } from 'preact/hooks';
import { TitleInput } from './components/TitleInput.jsx';
import { BodyEditor } from './components/BodyEditor.jsx';
import { Sidebar } from './components/Sidebar.jsx';
import { SaveProblem } from './components/SaveProblem.jsx';
import { EntrySaver } from './entry-saver.js';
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
        case 'SET_SAVE_PROBLEM':
            return { ...state, saveProblem: action.value };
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
        saveProblem: null,
        feedback: null,
    });

    const [saver] = useState(
        () => new EntrySaver(initData, (problem) => dispatch({ type: 'SET_SAVE_PROBLEM', value: problem })),
    );
    const feedbackTimerRef = useRef(null);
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
        if (data.message) {
            console.log(data.message);
        }
        return true;
    }, [showFeedback]);

    useEffect(() => {
        const handleBeforeUnload = (event) => {
            if (!saver.hasUnsavedChanges()) return;
            saver.saveNow();
            event.preventDefault();
        };
        // Leaving: phones may kill a hidden page without beforeunload.
        // Coming back: the user may have just logged in again in another tab.
        const saveNow = () => saver.saveNow();
        window.addEventListener('beforeunload', handleBeforeUnload);
        window.addEventListener('online', saveNow);
        document.addEventListener('visibilitychange', saveNow);
        return () => {
            window.removeEventListener('beforeunload', handleBeforeUnload);
            window.removeEventListener('online', saveNow);
            document.removeEventListener('visibilitychange', saveNow);
        };
    }, [saver]);

    const handleTitleChange = useCallback((title) => {
        dispatch({ type: 'SET_TITLE', value: title });
        saver.change('title', title);
    }, [saver]);

    const handleBodyChange = useCallback((body) => {
        dispatch({ type: 'SET_BODY', value: body });
        saver.change('body', body);
    }, [saver]);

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
            const data = await saver.updateVisibility(visibility);
            if (handleApiResponse(data)) {
                dispatch({ type: 'SET_VISIBILITY', value: visibility });
            }
        } catch (err) {
            showFeedback({ type: 'error', message: `Failed to update visibility: ${err.message}` });
        }
    }, [saver, handleApiResponse, showFeedback]);

    const handleDelete = useCallback(async () => {
        try {
            const data = await api.deleteEntry(initData.path);
            if (data.redirect) {
                saver.discard();
                window.location.href = data.redirect;
            } else if (data.error) {
                showFeedback({ type: 'error', message: data.error });
            }
        } catch (err) {
            showFeedback({ type: 'error', message: `Failed to delete entry: ${err.message}` });
        }
    }, [initData.path, saver, showFeedback]);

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
                <SaveProblem problem={state.saveProblem} />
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
