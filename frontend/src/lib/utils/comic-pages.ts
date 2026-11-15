export function comicPageGroups(total: number, spread: 'off' | 'even' | 'odd' | 'auto', widePages: ReadonlySet<number> = new Set()): number[][] {
	const groups: number[][] = [];
	let page = 1;
	if (spread === 'even' && total > 0) { groups.push([1]); page = 2; }
	const size = spread === 'even' || spread === 'odd' ? 2 : 1;
	for (; page <= total;) {
		const pair = size === 2 && page < total && !widePages.has(page) && !widePages.has(page + 1);
		groups.push(pair ? [page, page + 1] : [page]);
		page += pair ? 2 : 1;
	}
	return groups;
}

export function comicGroupIndex(groups: number[][], page: number): number {
	return Math.max(0, groups.findIndex(group => group.includes(page)));
}

export function comicSnapIndex(offset: number, width: number, count: number): number {
	return width > 0 ? Math.max(0, Math.min(count - 1, Math.round(Math.abs(offset) / width))) : 0;
}
