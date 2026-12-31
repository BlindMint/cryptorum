import { defaultSvgThemeColor, themeSvgMarkup, isPngIconDataUrl } from '$lib/utils/custom-icons';
import { lenientSearchMatch } from '$lib/utils/search';
import tablerNames from '$lib/icons/tabler-outline.json';
import lucideNames from '$lib/icons/lucide-outline.json';
import phosphorNames from '$lib/icons/phosphor-regular.json';
import mingcuteNames from '$lib/icons/mingcute-line.json';
import remixNames from '$lib/icons/remix-line.json';
import iconoirNames from '$lib/icons/iconoir-outline.json';
import heroiconsNames from '$lib/icons/heroicons-outline.json';
import featherNames from '$lib/icons/feather-outline.json';
import gameIconsNames from '$lib/icons/game-icons-solid.json';

export type SpriteIconSource =
	| 'tabler'
	| 'lucide'
	| 'phosphor'
	| 'mingcute'
	| 'remix'
	| 'iconoir'
	| 'heroicons'
	| 'feather'
	| 'game-icons';

export type BuiltinIconSource = SpriteIconSource;
export type LibraryIconSource = SpriteIconSource | 'custom' | 'image';

export const DEFAULT_LIBRARY_ICON = 'tabler|book';
export const DEFAULT_AUDIO_LIBRARY_ICON = 'tabler|music';
export const DEFAULT_SHELF_ICON = 'tabler|bookmark';
export const DEFAULT_MAGIC_SHELF_ICON = 'tabler|sparkles';

export interface LibraryIconDefinition {
	source: BuiltinIconSource;
	name: string;
	label: string;
	svg: string;
	value: string;
}

export interface SpriteIconPack {
	id: SpriteIconSource;
	label: string;
	spriteUrl: string;
	viewBox: string;
	icons: LibraryIconDefinition[];
	byName: Map<string, LibraryIconDefinition>;
}

export interface ParsedLibraryIcon {
	rawSvg?: string;
	useThemeColor?: boolean;
	imageDataUrl?: string;
	source: LibraryIconSource;
	name: string;
	label: string;
	svg: string;
	value: string;
}

function formatIconLabel(name: string): string {
	return name
		.split('-')
		.map((word) => word.charAt(0).toUpperCase() + word.slice(1))
		.join(' ');
}

function createSpritePack(spec: {
	id: SpriteIconSource;
	label: string;
	spriteUrl: string;
	viewBox: string;
	svgAttrs?: string;
	names: string[];
}): SpriteIconPack {
	const attrs = spec.svgAttrs ? ` ${spec.svgAttrs}` : '';
	const icons: LibraryIconDefinition[] = spec.names.map((name) => ({
		source: spec.id,
		name,
		label: formatIconLabel(name),
		value: `${spec.id}|${name}`,
		svg: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="${spec.viewBox}"${attrs} aria-hidden="true"><use href="${spec.spriteUrl}#${name}"/></svg>`
	}));
	return {
		id: spec.id,
		label: spec.label,
		spriteUrl: spec.spriteUrl,
		viewBox: spec.viewBox,
		icons,
		byName: new Map(icons.map((icon) => [icon.name, icon]))
	};
}

// Modular sprite pack registry. Removing a pack only requires deleting its entry here,
// its catalog JSON in src/lib/icons/, and its folder in static/icons/.
export const SPRITE_ICON_PACKS: readonly SpriteIconPack[] = [
	createSpritePack({
		id: 'tabler',
		label: 'Tabler',
		spriteUrl: '/icons/tabler/outline.svg',
		viewBox: '0 0 24 24',
		svgAttrs: 'fill="none" stroke="currentColor" stroke-width="2"',
		names: tablerNames
	}),
	createSpritePack({
		id: 'lucide',
		label: 'Lucide',
		spriteUrl: '/icons/lucide/outline.svg',
		viewBox: '0 0 24 24',
		names: lucideNames
	}),
	createSpritePack({
		id: 'phosphor',
		label: 'Phosphor',
		spriteUrl: '/icons/phosphor/regular.svg',
		viewBox: '0 0 256 256',
		names: phosphorNames
	}),
	createSpritePack({
		id: 'mingcute',
		label: 'MingCute',
		spriteUrl: '/icons/mingcute/line.svg',
		viewBox: '0 0 24 24',
		names: mingcuteNames
	}),
	createSpritePack({
		id: 'remix',
		label: 'Remix',
		spriteUrl: '/icons/remix/line.svg',
		viewBox: '0 0 24 24',
		names: remixNames
	}),
	createSpritePack({
		id: 'iconoir',
		label: 'Iconoir',
		spriteUrl: '/icons/iconoir/outline.svg',
		viewBox: '0 0 24 24',
		names: iconoirNames
	}),
	createSpritePack({
		id: 'heroicons',
		label: 'Heroicons',
		spriteUrl: '/icons/heroicons/outline.svg',
		viewBox: '0 0 24 24',
		names: heroiconsNames
	}),
	createSpritePack({
		id: 'feather',
		label: 'Feather',
		spriteUrl: '/icons/feather/outline.svg',
		viewBox: '0 0 24 24',
		names: featherNames
	}),
	createSpritePack({
		id: 'game-icons',
		label: 'Game Icons',
		spriteUrl: '/icons/game-icons/solid.svg',
		viewBox: '0 0 512 512',
		names: gameIconsNames
	})
];

const spritePacksById = new Map<SpriteIconSource, SpriteIconPack>(
	SPRITE_ICON_PACKS.map((pack) => [pack.id, pack])
);

export const TABLER_LIBRARY_ICONS: LibraryIconDefinition[] =
	spritePacksById.get('tabler')?.icons ?? [];

export const ICON_PACK_LABELS: Record<BuiltinIconSource, string> = {
	tabler: 'Tabler',
	lucide: 'Lucide',
	phosphor: 'Phosphor',
	mingcute: 'MingCute',
	remix: 'Remix',
	iconoir: 'Iconoir',
	heroicons: 'Heroicons',
	feather: 'Feather',
	'game-icons': 'Game Icons'
};

export const ALL_LIBRARY_ICONS: LibraryIconDefinition[] = SPRITE_ICON_PACKS.flatMap(
	(pack) => pack.icons
);

// Backward-compatible fallbacks for previously saved legacy Prime / built-in SVG / bare names.
const LEGACY_PRIME_MAP: Record<string, [SpriteIconSource, string]> = {
	book: ['tabler', 'book'],
	bookmark: ['tabler', 'bookmark'],
	library: ['lucide', 'library'],
	folder: ['tabler', 'folder'],
	search: ['tabler', 'search'],
	tag: ['tabler', 'tag'],
	globe: ['lucide', 'globe'],
	star: ['tabler', 'star'],
	heart: ['tabler', 'heart'],
	cog: ['tabler', 'settings'],
	users: ['tabler', 'users'],
	trash: ['tabler', 'trash'],
	sparkles: ['tabler', 'sparkles'],
	image: ['lucide', 'image'],
	music: ['tabler', 'music'],
	fire: ['tabler', 'flame']
};

function resolveSpriteIcon(source: SpriteIconSource, name: string): LibraryIconDefinition | undefined {
	return spritePacksById.get(source)?.byName.get(name);
}

export function isSpriteIconSource(source: string): source is SpriteIconSource {
	return spritePacksById.has(source as SpriteIconSource);
}

export function getIconsForSource(source: BuiltinIconSource): LibraryIconDefinition[] {
	return spritePacksById.get(source)?.icons ?? [];
}

interface IndexedIcon {
	icon: LibraryIconDefinition;
	nameLower: string;
	labelLower: string;
	haystack: string;
}

const iconIndexCache = new WeakMap<ReadonlyArray<LibraryIconDefinition>, IndexedIcon[]>();

function getIndexedIcons(icons: ReadonlyArray<LibraryIconDefinition>): IndexedIcon[] {
	let indexed = iconIndexCache.get(icons);
	if (!indexed) {
		indexed = icons.map((icon) => {
			const nameLower = icon.name.toLowerCase();
			const labelLower = icon.label.toLowerCase();
			const packLower = ICON_PACK_LABELS[icon.source].toLowerCase();
			return {
				icon,
				nameLower,
				labelLower,
				haystack: `${nameLower} ${labelLower} ${packLower}`
			};
		});
		iconIndexCache.set(icons, indexed);
	}
	return indexed;
}

/**
 * Fast, ranked search across icon catalogs (scales cleanly to 19,000+ icons).
 * Exact matches rank first, then prefix matches, then substring/multi-token matches,
 * with a fuzzy fallback for typos when direct matches are sparse.
 */
export function searchLibraryIcons(
	icons: ReadonlyArray<LibraryIconDefinition>,
	rawQuery: string
): LibraryIconDefinition[] {
	const trimmed = rawQuery.trim().toLowerCase();
	if (!trimmed) return icons as LibraryIconDefinition[];

	const tokens = trimmed.split(/[\s_-]+/).filter(Boolean);
	const indexed = getIndexedIcons(icons);

	const exact: LibraryIconDefinition[] = [];
	const prefix: LibraryIconDefinition[] = [];
	const contains: LibraryIconDefinition[] = [];
	const unmatched: IndexedIcon[] = [];

	for (let i = 0; i < indexed.length; i++) {
		const entry = indexed[i];
		const { nameLower, labelLower, haystack, icon } = entry;
		if (nameLower === trimmed || labelLower === trimmed) {
			exact.push(icon);
			continue;
		}
		if (nameLower.startsWith(trimmed) || labelLower.startsWith(trimmed)) {
			prefix.push(icon);
			continue;
		}
		let allTokensMatch = true;
		for (let t = 0; t < tokens.length; t++) {
			if (!haystack.includes(tokens[t])) {
				allTokensMatch = false;
				break;
			}
		}
		if (allTokensMatch) {
			contains.push(icon);
		} else {
			unmatched.push(entry);
		}
	}

	prefix.sort((a, b) => a.name.length - b.name.length);
	contains.sort((a, b) => a.name.length - b.name.length);

	const directCount = exact.length + prefix.length + contains.length;
	if (directCount >= 40 || trimmed.length < 3) {
		return [...exact, ...prefix, ...contains];
	}

	// Fuzzy fallback for typos when direct substring hits are sparse
	const fuzzy: LibraryIconDefinition[] = [];
	for (let i = 0; i < unmatched.length; i++) {
		const entry = unmatched[i];
		if (lenientSearchMatch(trimmed, `${entry.nameLower} ${entry.labelLower}`)) {
			fuzzy.push(entry.icon);
		}
	}
	fuzzy.sort((a, b) => a.name.length - b.name.length);

	return [...exact, ...prefix, ...contains, ...fuzzy];
}

const ALLOWED_SVG_TAGS = new Set([
	'svg', 'g', 'path', 'circle', 'ellipse', 'rect', 'line', 'polyline', 'polygon',
	'defs', 'clippath', 'mask', 'lineargradient', 'radialgradient', 'stop', 'symbol',
	'use', 'title', 'desc', 'image'
]);

const DROP_SUBTREE_TAGS = new Set([
	'script', 'foreignobject', 'style', 'iframe', 'object', 'embed', 'applet',
	'audio', 'video', 'canvas', 'template', 'noscript', 'textarea', 'xmp'
]);

const ALLOWED_SVG_ATTRS = new Set([
	'xmlns', 'xmlns:xlink', 'viewbox', 'width', 'height', 'x', 'y', 'x1', 'y1', 'x2', 'y2',
	'cx', 'cy', 'r', 'rx', 'ry', 'd', 'points', 'fill', 'fill-opacity', 'fill-rule',
	'stroke', 'stroke-width', 'stroke-linecap', 'stroke-linejoin', 'stroke-miterlimit',
	'stroke-dasharray', 'stroke-dashoffset', 'stroke-opacity', 'opacity', 'color',
	'transform', 'transform-origin', 'preserveaspectratio', 'id', 'class', 'role',
	'aria-hidden', 'aria-label', 'focusable', 'clip-path', 'clip-rule', 'mask',
	'offset', 'stop-color', 'stop-opacity', 'gradientunits', 'gradienttransform',
	'spreadmethod', 'fx', 'fy', 'fr', 'style', 'href', 'xlink:href', 'vector-effect',
	'paint-order', 'shape-rendering'
]);

function isSafeSvgHref(tagName: string, rawValue: string): boolean {
	const value = rawValue.trim();
	if (!value) return false;
	if (tagName === 'image') {
		return isPngIconDataUrl(value);
	}
	if (tagName === 'use') {
		return /^#[a-zA-Z_][\w:-]*$/.test(value) || /^\/icons\/[a-zA-Z0-9/_-]+\.svg#[a-zA-Z0-9_-]+$/.test(value);
	}
	return false;
}

function isSafeSvgStyle(rawValue: string): boolean {
	const normalized = rawValue.replace(/\/\*[\s\S]*?\*\//g, '').toLowerCase();
	return !/(?:url\s*\(|expression\s*\(|@import|javascript:|vbscript:|behavior\s*:|-moz-binding)/i.test(normalized);
}

function sanitizeSvgAttributes(tagName: string, rawAttrs: string): string {
	const kept: string[] = [];
	const attrRegex = /([^\s"'=<>`/]+)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'=<>`]+)))?/g;
	let match: RegExpExecArray | null;
	while ((match = attrRegex.exec(rawAttrs)) !== null) {
		const origName = match[1];
		const lowerName = origName.toLowerCase();
		if (lowerName.startsWith('on') || !ALLOWED_SVG_ATTRS.has(lowerName)) {
			continue;
		}
		const val = match[2] ?? match[3] ?? match[4] ?? '';
		if (lowerName === 'href' || lowerName === 'xlink:href') {
			if (!isSafeSvgHref(tagName, val)) continue;
		} else if (lowerName === 'style') {
			if (!isSafeSvgStyle(val)) continue;
		} else if (/(?:javascript|vbscript|data\s*:\s*text\/html|data\s*:\s*image\/svg)/i.test(val)) {
			continue;
		}
		const quote = match[3] !== undefined && match[2] === undefined ? "'" : '"';
		const escapedVal = quote === '"' ? val.replace(/"/g, '&quot;') : val.replace(/'/g, '&#39;');
		kept.push(`${origName}=${quote}${escapedVal}${quote}`);
	}
	return kept.length > 0 ? ' ' + kept.join(' ') : '';
}

export function sanitizeSvgMarkup(svg: string): string {
	if (!svg || !svg.trim()) return '';
	// Strip XML comments, DOCTYPE/ENTITY declarations, CDATA, and processing instructions.
	let cleaned = svg
		.replace(/<!--[\s\S]*?-->/g, '')
		.replace(/<!\[CDATA\[[\s\S]*?\]\]>/gi, '')
		.replace(/<!DOCTYPE[\s\S]*?>/gi, '')
		.replace(/<\?[\s\S]*?\?>/g, '')
		.trim();

	let out = '';
	let i = 0;
	let skipDepth = 0;
	let skipTag = '';

	while (i < cleaned.length) {
		const lt = cleaned.indexOf('<', i);
		if (lt === -1) {
			if (skipDepth === 0) out += cleaned.slice(i);
			break;
		}
		if (skipDepth === 0 && lt > i) {
			out += cleaned.slice(i, lt);
		}
		// Find matching '>' respecting quoted attribute strings
		let gt = -1;
		let quoteChar = '';
		for (let j = lt + 1; j < cleaned.length; j++) {
			const ch = cleaned[j];
			if (quoteChar) {
				if (ch === quoteChar) quoteChar = '';
			} else if (ch === '"' || ch === "'") {
				quoteChar = ch;
			} else if (ch === '>') {
				gt = j;
				break;
			}
		}
		if (gt === -1) {
			// Unterminated tag: drop remainder safely
			break;
		}

		const rawTag = cleaned.slice(lt + 1, gt).trim();
		i = gt + 1;
		if (!rawTag || rawTag.startsWith('!')) continue;

		const isClosing = rawTag.startsWith('/');
		const isSelfClosing = !isClosing && rawTag.endsWith('/');
		const inner = rawTag.replace(/^\/+/, '').replace(/\/+$/, '').trim();
		const nameMatch = /^([a-zA-Z][\w:-]*)/.exec(inner);
		if (!nameMatch) continue;
		const origTagName = nameMatch[1];
		const lowerTagName = origTagName.toLowerCase();

		if (skipDepth > 0) {
			if (lowerTagName === skipTag) {
				if (isClosing) skipDepth--;
				else if (!isSelfClosing) skipDepth++;
			}
			continue;
		}

		if (DROP_SUBTREE_TAGS.has(lowerTagName)) {
			if (!isClosing && !isSelfClosing) {
				skipTag = lowerTagName;
				skipDepth = 1;
			}
			continue;
		}

		if (!ALLOWED_SVG_TAGS.has(lowerTagName)) {
			continue;
		}

		if (isClosing) {
			out += `</${origTagName}>`;
		} else {
			const rawAttrs = inner.slice(origTagName.length);
			const safeAttrs = sanitizeSvgAttributes(lowerTagName, rawAttrs);
			out += `<${origTagName}${safeAttrs}${isSelfClosing ? '/>' : '>'}`;
		}
	}

	const result = out.trim();
	if (!/^<svg[\s>]/i.test(result)) {
		return '';
	}
	return result;
}

export function serializeCustomLibraryIcon(name: string, svg: string, useThemeColor?: boolean): string {
	return `custom|${encodeURIComponent(name.trim())}|${encodeURIComponent(svg.trim())}${useThemeColor === undefined ? '' : useThemeColor ? '|theme' : '|original'}`;
}

export function serializePngLibraryIcon(name: string, dataUrl: string): string {
	if (!isPngIconDataUrl(dataUrl)) throw new Error('Invalid PNG icon.');
	return `image|${encodeURIComponent(name.trim())}|${dataUrl}`;
}

export function parseLibraryIcon(value: string | null | undefined): ParsedLibraryIcon | null {
	if (!value || !value.trim()) return null;

	const trimmed = value.trim();
	const customMatch = /^custom\|([^|]+)\|([^|]+)(?:\|(theme|original))?$/.exec(trimmed);
	if (customMatch) {
		try {
			const name = decodeURIComponent(customMatch[1]);
			const rawSvg = decodeURIComponent(customMatch[2]);
			const useThemeColor = customMatch[3] ? customMatch[3] === 'theme' : defaultSvgThemeColor(rawSvg);
			const safeSvg = sanitizeSvgMarkup(rawSvg);
			return {
				source: 'custom',
				name,
				label: name,
				rawSvg,
				useThemeColor,
				svg: useThemeColor ? themeSvgMarkup(safeSvg) : safeSvg,
				value: trimmed
			};
		} catch {
			return null;
		}
	}
	const imageMatch = /^image\|([^|]+)\|(.+)$/.exec(trimmed);
	if (imageMatch) {
		try {
			const name = decodeURIComponent(imageMatch[1]);
			const imageDataUrl = imageMatch[2];
			if (!isPngIconDataUrl(imageDataUrl)) return null;
			return {
				source: 'image',
				name,
				label: name,
				imageDataUrl,
				value: trimmed,
				svg: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" aria-hidden="true"><image href="${imageDataUrl}" width="24" height="24" preserveAspectRatio="xMidYMid meet"/></svg>`
			};
		} catch {
			return null;
		}
	}

	const normalized = /^([a-z0-9-]+)\|(.+)$/.exec(trimmed);
	if (normalized) {
		const source = normalized[1];
		const name = normalized[2];
		if (isSpriteIconSource(source)) {
			const icon = resolveSpriteIcon(source, name);
			return icon ? { ...icon } : { source, name, label: name, svg: '', value: trimmed };
		}
		if (source === 'prime') {
			const mapped = LEGACY_PRIME_MAP[name];
			const icon = mapped
				? resolveSpriteIcon(mapped[0], mapped[1])
				: (resolveSpriteIcon('tabler', name) ?? resolveSpriteIcon('lucide', name));
			return icon ? { ...icon } : { source: 'tabler', name, label: name, svg: '', value: trimmed };
		}
		if (source === 'svg') {
			const icon = resolveSpriteIcon('lucide', name) ?? resolveSpriteIcon('tabler', name);
			return icon ? { ...icon } : { source: 'lucide', name, label: name, svg: '', value: trimmed };
		}
	}

	const mappedBare = LEGACY_PRIME_MAP[trimmed];
	const bareIcon = mappedBare
		? resolveSpriteIcon(mappedBare[0], mappedBare[1])
		: (resolveSpriteIcon('tabler', trimmed) ?? resolveSpriteIcon('lucide', trimmed));
	if (bareIcon) return { ...bareIcon };

	return {
		source: 'tabler',
		name: trimmed,
		label: trimmed,
		svg: '',
		value: `tabler|${trimmed}`
	};
}

export interface IconGridLayout {
	cols: number;
	rows: number;
	pageSize: number;
	needsScrollFallback: boolean;
}

export const ICON_TILE_MIN_WIDTH = 96;
export const ICON_TILE_HEIGHT = 100;
export const ICON_GRID_GAP = 10;

export function calculateIconGridLayout(width: number, height: number): IconGridLayout {
	const safeW = Number.isFinite(width) && width > 0 ? width : 800;
	const safeH = Number.isFinite(height) && height > 0 ? height : 460;
	const minCols = safeW < 340 ? 2 : 3;
	const cols = Math.max(
		minCols,
		Math.floor((safeW + ICON_GRID_GAP) / (ICON_TILE_MIN_WIDTH + ICON_GRID_GAP))
	);
	const exactRows = Math.floor((safeH + ICON_GRID_GAP) / (ICON_TILE_HEIGHT + ICON_GRID_GAP));
	const rows = Math.max(2, exactRows);
	return {
		cols,
		rows,
		pageSize: cols * rows,
		needsScrollFallback: exactRows < 2
	};
}

export function iconButtonLabel(icon: string | null | undefined): string {
	const parsed = parseLibraryIcon(icon);
	if (!parsed) return '';
	if (parsed.source === 'custom') return `Custom SVG: ${parsed.name}`;
	if (parsed.source === 'image') return `PNG: ${parsed.name}`;
	return `${ICON_PACK_LABELS[parsed.source]}: ${parsed.name}`;
}
