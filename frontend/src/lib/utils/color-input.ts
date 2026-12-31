export function normalizeHexColor(value: string): string | null {
	const trimmed = value.trim();
	const match = /^#?([a-f\d]{3}|[a-f\d]{6})$/i.exec(trimmed);
	if (!match) return null;
	let hex = match[1];
	if (hex.length === 3) {
		hex = hex
			.split('')
			.map((char) => char + char)
			.join('');
	}
	return `#${hex.toLowerCase()}`;
}

export function clampColorChannel(value: number): number {
	return Math.max(0, Math.min(255, Math.round(value)));
}

export function hexToRgbComponents(hex: string): { r: number; g: number; b: number } | null {
	const normalized = normalizeHexColor(hex);
	if (!normalized) return null;
	const parts = normalized.slice(1).match(/.{2}/g);
	if (!parts || parts.length !== 3) return null;
	return {
		r: parseInt(parts[0], 16),
		g: parseInt(parts[1], 16),
		b: parseInt(parts[2], 16)
	};
}

export function rgbComponentsToHex(r: number, g: number, b: number): string {
	return `#${[r, g, b].map((value) => clampColorChannel(value).toString(16).padStart(2, '0')).join('')}`;
}

export function rgbStringToHex(value: string): string | null {
	const trimmed = value.trim();
	const match =
		trimmed.match(/^rgb\s*\(\s*(\d{1,3})\s*[, ]\s*(\d{1,3})\s*[, ]\s*(\d{1,3})\s*\)$/i) ??
		trimmed.match(/^(\d{1,3})\s*[, ]\s*(\d{1,3})\s*[, ]\s*(\d{1,3})$/);
	if (!match) return null;
	const r = Number(match[1]);
	const g = Number(match[2]);
	const b = Number(match[3]);
	if ([r, g, b].some((channel) => Number.isNaN(channel) || channel < 0 || channel > 255)) return null;
	return rgbComponentsToHex(r, g, b);
}

export function rgbComponentsToString(hex: string): string {
	const rgb = hexToRgbComponents(hex);
	if (!rgb) return 'rgb(0, 0, 0)';
	return `rgb(${rgb.r}, ${rgb.g}, ${rgb.b})`;
}

export function parseColorInput(value: string): string | null {
	return normalizeHexColor(value) ?? rgbStringToHex(value);
}

export function resolvePreviewColor(value: string, fallback: string): string {
	return parseColorInput(value) ?? fallback;
}

export function isValidThemeColor(value: string): boolean {
	return parseColorInput(value) !== null;
}
