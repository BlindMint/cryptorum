export interface ContinuousLinkDecision {
	kind: 'ignore' | 'external' | 'internal';
	href: string;
	fragment: string;
}

export function classifyContinuousLink(rawHref: string): ContinuousLinkDecision {
	const href = rawHref.trim();
	if (!href) {
		return { kind: 'ignore', href: '', fragment: '' };
	}

	const lower = href.toLowerCase();
	if (lower.startsWith('http://') || lower.startsWith('https://')) {
		return { kind: 'external', href, fragment: '' };
	}
	if (lower.startsWith('mailto:') || lower.startsWith('tel:') || lower.startsWith('javascript:')) {
		return { kind: 'ignore', href, fragment: '' };
	}

	const hashIndex = href.indexOf('#');
	const pathPart = (hashIndex >= 0 ? href.slice(0, hashIndex) : href).split('?')[0].toLowerCase();
	const isInternal =
		href.startsWith('#') ||
		pathPart.includes('/continuous/media/') ||
		pathPart.endsWith('.html') ||
		pathPart.endsWith('.htm') ||
		pathPart.endsWith('.xhtml') ||
		pathPart.endsWith('.xml');

	if (!isInternal) {
		return { kind: 'ignore', href, fragment: '' };
	}

	let fragment = hashIndex >= 0 ? href.slice(hashIndex + 1).split('?')[0].trim() : '';
	if (fragment) {
		try {
			fragment = decodeURIComponent(fragment);
		} catch {
			// Keep raw fragment when not valid percent-encoding.
		}
	}

	return { kind: 'internal', href, fragment };
}

function normalizeLabel(value: string): string {
	return value.replace(/\s+/g, ' ').trim().toLowerCase();
}

export function findContinuousAnchorTarget(
	container: HTMLElement,
	item: { id?: string | null; href?: string | null; label?: string | null }
): HTMLElement | null {
	const ids = [
		item.id,
		item.href?.includes('#') ? item.href.split('#').pop() : null
	].filter((value): value is string => typeof value === 'string' && value.trim().length > 0);

	const doc = container.ownerDocument;
	for (const id of ids) {
		const byId = doc?.getElementById(id);
		if (byId && container.contains(byId)) {
			return byId;
		}

		const escaped = typeof CSS !== 'undefined' && typeof CSS.escape === 'function'
			? CSS.escape(id)
			: id.replace(/([^\w-])/g, '\\$1');
		const direct = container.querySelector<HTMLElement>(`#${escaped}, a[name="${escaped}"]`);
		if (direct) return direct;

		const suffixMatch = Array.from(container.querySelectorAll<HTMLElement>('[id], a[name]'))
			.find((el) => el.id === id || el.id.endsWith(id) || el.getAttribute('name') === id || el.getAttribute('name')?.endsWith(id));
		if (suffixMatch) return suffixMatch;
	}

	const label = normalizeLabel(item.label || '');
	if (!label) return null;

	const headings = Array.from(container.querySelectorAll<HTMLElement>('h1, h2, h3, h4, h5, h6, [role="heading"]'));
	const exactHeading = headings.find((el) => normalizeLabel(el.textContent || '') === label);
	if (exactHeading) return exactHeading;

	return (
		headings.find((el) => {
			const headingText = normalizeLabel(el.textContent || '');
			return headingText.length >= 4 && (label.endsWith(headingText) || headingText.endsWith(label));
		}) || null
	);
}
