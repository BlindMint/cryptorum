export const bulkFields = ['authors', 'publisher', 'language', 'series', 'series_number', 'status', 'rating', 'tags'] as const;
import { formatProgressLabel } from '$lib/utils/cover-progress';

export type BulkField = typeof bulkFields[number];
export type BulkMode = 'keep' | 'add' | 'remove' | 'replace' | 'clear' | 'set' | 'fill-missing' | 'sequence' | 'modify';
export interface BulkDraft { mode: BulkMode; text: string; values: string[]; rating: number; clear?: boolean; removeText?: string; }
export type BulkDrafts = Record<BulkField, BulkDraft>;
export interface BulkOperation { mode: BulkMode; value?: string | number; values?: string[]; remove?: string[]; }
export interface BulkState {
	authors: string[]; publisher: string; language: string; series: string; series_number: number;
	series_number_display: string; status: string; rating: number; tags: string[]; percent: number; speed_percent: number;
}
export interface BulkPreviewBook { id: number; title: string; before: BulkState; after: BulkState; changes: BulkField[]; fingerprint: string; }
export interface BulkPreview {
	books: BulkPreviewBook[]; total: number; changed_count: number;
	common: Record<BulkField, { value: unknown; mixed: boolean; empty: number }>;
}
export const bulkLabels: Record<BulkField, string> = {
	authors: 'Authors', publisher: 'Publisher', language: 'Language', series: 'Series',
	series_number: 'Series number', status: 'Reading status', rating: 'Rating', tags: 'Tags'
};
export const bulkModeLabels: Record<BulkMode, string> = {
	keep: 'Keep unchanged', add: 'Add', remove: 'Remove', replace: 'Replace', clear: 'Clear',
	set: 'Set', 'fill-missing': 'Fill missing', sequence: 'Number sequentially', modify: 'Add and remove'
};
export function newBulkDrafts(): BulkDrafts {
	return Object.fromEntries(bulkFields.map(field => [field, {
		mode: field === 'authors' ? 'replace' : field === 'tags' ? 'add' : 'set',
		text: '', values: [''], rating: 0, clear: false, removeText: ''
	}])) as BulkDrafts;
}
const splitTags = (text: string) => text.split(',').map(value => value.trim()).filter(Boolean);
export function buildBulkOperations(drafts: BulkDrafts): Partial<Record<BulkField, BulkOperation>> {
	const operations: Partial<Record<BulkField, BulkOperation>> = {};
	for (const field of bulkFields) {
		const draft = drafts[field];
		if (draft.mode === 'keep') continue;
		if (field === 'tags' && draft.mode === 'add') {
			const values = splitTags(draft.text), remove = splitTags(draft.removeText || '');
			if (draft.clear) operations.tags = values.length ? { mode: 'replace', values } : { mode: 'clear' };
			else if (values.length && remove.length) operations.tags = { mode: 'modify', values, remove };
			else if (values.length) operations.tags = { mode: 'add', values };
			else if (remove.length) operations.tags = { mode: 'remove', values: remove };
			continue;
		}
		if (draft.clear || draft.mode === 'clear' || draft.mode === 'sequence') {
			operations[field] = { mode: draft.clear ? 'clear' : draft.mode };
			continue;
		}
		const op: BulkOperation = { mode: draft.mode };
		if (field === 'authors') {
			op.values = draft.values.map(value => value.trim()).filter(Boolean);
			if (!op.values.length) continue;
		} else if (field === 'tags') {
			op.values = splitTags(draft.text);
			if (!op.values.length) continue;
		} else if (field === 'rating') {
			if (!draft.rating) continue;
			op.value = draft.rating * 2;
		} else {
			if (!draft.text.trim()) continue;
			op.value = draft.text.trim();
		}
		operations[field] = op;
	}
	return operations;
}
export function bulkDraftError(drafts: BulkDrafts, start: number, increment: number): string {
	for (const [field, op] of Object.entries(buildBulkOperations(drafts))) {
		if (op.mode === 'clear') continue;
		if (op.mode === 'sequence') {
			if (!Number.isFinite(start) || start < 0 || !Number.isFinite(increment) || increment <= 0) return 'Enter a nonnegative starting number and a positive increment.';
		} else if (op.values && op.values.length === 0) return `Enter at least one value for ${bulkLabels[field as BulkField]}.`;
		else if (op.value === '' || op.value === 0) return `Enter a value for ${bulkLabels[field as BulkField]}.`;
	}
	return '';
}
export function displayBulkValue(field: BulkField, state: BulkState): string {
	if (field === 'status') return `${({ unread: 'Unread', reading: 'Currently Reading', finished: 'Already Read' })[state.status] || state.status} · ${formatProgressLabel(state.percent)}`;
	if (field === 'rating') return state.rating ? `${state.rating / 2} stars` : 'Not rated';
	if (field === 'series_number') return state.series_number_display || (state.series_number ? String(state.series_number) : 'Not set');
	const value = state[field];
	return Array.isArray(value) ? value.join(', ') || 'Empty' : String(value || 'Empty');
}
export function moveBulkBook(ids: number[], id: number, target: number): number[] {
	const from = ids.indexOf(id), to = ids.indexOf(target);
	if (from < 0 || to < 0 || from === to) return ids;
	const next = [...ids]; next.splice(from, 1); next.splice(to, 0, id); return next;
}
