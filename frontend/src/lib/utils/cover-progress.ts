import { isAudioFormat } from '$lib/utils/book-formats';

/** True when a book should show cover progress (bar and optional chip). */
export function bookHasCoverProgress(book: { opened?: boolean | number | null; percent?: number | null } | null | undefined): boolean {
	if (!book) return false;
	const opened = book.opened === true || book.opened === 1;
	return opened && (Number(book.percent) || 0) > 0;
}

/** Started books also need a resume chip before their percentage advances. */
export function bookHasCoverProgressChip(book: { opened?: boolean | number | null; percent?: number | null; status?: string | null } | null | undefined): boolean {
	return bookHasCoverProgress(book) || !!book && (book.opened === true || book.opened === 1) && book.status === 'reading';
}

/** Format a 0–100 progress percentage with 1 decimal place, keeping 0 and 100 clean. */
export function formatProgressPercent(percent: number | null | undefined): string {
	const raw = Number(percent);
	if (!Number.isFinite(raw) || raw <= 0) return '0';
	if (raw >= 100) return '100';
	const rounded = Math.round(raw * 10) / 10;
	if (rounded <= 0) return '0';
	if (rounded >= 100) return '100';
	return rounded.toFixed(1);
}

export function formatProgressLabel(percent: number | null | undefined): string {
	return `${formatProgressPercent(percent)}%`;
}

export function formatCoverProgressPercent(percent: number | null | undefined): string {
	return formatProgressPercent(percent);
}

export function getProgressChipAriaLabel(
	title: string | null | undefined,
	percent: number | null | undefined,
	format?: string | null
): string {
	const name = title || 'book';
	const formatted = formatCoverProgressPercent(percent);
	if (isAudioFormat(format)) {
		return `Continue listening to ${name}, ${formatted}%`;
	}
	return `Continue reading ${name}, ${formatted}%`;
}
