import { useReducer, useCallback, useEffect, useRef, useState } from 'preact/hooks';
import { TitleInput } from './components/TitleInput.jsx';
import { BodyEditor } from './components/BodyEditor.jsx';
import { Sidebar } from './components/Sidebar.jsx';
import { SaveProblem } from './components/SaveProblem.jsx';
import { SyncStatus } from './components/SyncStatus.jsx';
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
        case 'SET_AI_WRITTEN':
            return { ...state, aiWritten: action.value };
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
        aiWritten: initData.ai_written,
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
        const commitNow = () => {
            api.commitNow(initData.path);
        };
        const handleVisibility = async () => {
            await saver.saveNow();
            if (document.visibilityState === 'hidden') commitNow();
        };
        window.addEventListener('beforeunload', handleBeforeUnload);
        // Navigating away does not always fire visibilitychange
        window.addEventListener('pagehide', commitNow);
        window.addEventListener('online', saveNow);
        document.addEventListener('visibilitychange', handleVisibility);
        return () => {
            window.removeEventListener('beforeunload', handleBeforeUnload);
            window.removeEventListener('pagehide', commitNow);
            window.removeEventListener('online', saveNow);
            document.removeEventListener('visibilitychange', handleVisibility);
        };
    }, [saver, initData]);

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
            const data = await saver.updateSetting('visibility', visibility);
            if (handleApiResponse(data)) {
                dispatch({ type: 'SET_VISIBILITY', value: visibility });
            }
        } catch (err) {
            showFeedback({ type: 'error', message: `Failed to update visibility: ${err.message}` });
        }
    }, [saver, handleApiResponse, showFeedback]);

    const handleAIWrittenChange = useCallback(async (aiWritten) => {
        // Show the new state at once, and put it back if it could not be saved
        dispatch({ type: 'SET_AI_WRITTEN', value: aiWritten });
        let saved = false;
        try {
            saved = handleApiResponse(await saver.updateSetting('ai_written', aiWritten));
        } catch (err) {
            showFeedback({ type: 'error', message: `Failed to update the AI mark: ${err.message}` });
        }
        if (!saved) dispatch({ type: 'SET_AI_WRITTEN', value: !aiWritten });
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

    const handleResolve = useCallback(async (keep) => {
        // Edits still in the editor belong to the draft
        await saver.saveNow();
        if (keep === 'draft' && saver.hasUnsavedChanges()) {
            showFeedback({ type: 'error', message: '保存できていない変更があるため、上書きしていません。' });
            return false;
        }
        const data = await api.resolveConflict(initData.path, keep);
        if (!handleApiResponse(data)) return false;
        if (keep === 'remote') {
            saver.discard();
            window.location.reload();
        }
        return true;
    }, [initData.path, saver, handleApiResponse, showFeedback]);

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
                <SyncStatus path={initData.path} onResolve={handleResolve} />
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
                aiWritten={state.aiWritten}
                path={initData.path}
                onVisibilityChange={handleVisibilityChange}
                onAIWrittenChange={handleAIWrittenChange}
                onDelete={handleDelete}
                onRegenerateImage={handleRegenerateImage}
            />
        </div>
    );
}
