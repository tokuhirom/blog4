import { useEffect, useRef } from 'preact/hooks';

/** Loads the next page shortly before the end of the list scrolls into view. */
export function LoadMore({ onLoad }) {
    const ref = useRef(null);

    useEffect(() => {
        const observer = new IntersectionObserver(
            ([entry]) => {
                if (entry.isIntersecting) onLoad();
            },
            { rootMargin: '1000px' },
        );
        observer.observe(ref.current);
        return () => observer.disconnect();
    }, [onLoad]);

    return <div ref={ref} />;
}
