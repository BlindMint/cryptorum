const SCROLL_PREFIX = 'cryptorum:scroll:';

function routeKey(): string {
	if (typeof window === 'undefined') return '';
	return `${window.location.pathname}${window.location.search}`;
}

function getScrollContainer(): HTMLElement | null {
	if (typeof document === 'undefined') return null;
	return document.querySelector<HTMLElement>('[data-app-scroll-container]');
}

export function saveRouteScrollPosition() {
	if (typeof window === 'undefined') return;
	const container = getScrollContainer();
	const y = container ? container.scrollTop : window.scrollY;
	sessionStorage.setItem(`${SCROLL_PREFIX}${routeKey()}`, String(y));
}

export function restoreRouteScrollPosition() {
	if (typeof window === 'undefined') return;
	const raw = sessionStorage.getItem(`${SCROLL_PREFIX}${routeKey()}`);
	if (!raw) return;
	const y = Number(raw);
	if (!Number.isFinite(y)) return;

	requestAnimationFrame(() => {
		requestAnimationFrame(() => {
			const container = getScrollContainer();
			if (container) {
				container.scrollTo({ top: y, behavior: 'auto' });
			} else {
				window.scrollTo(0, y);
			}
		});
	});
}
