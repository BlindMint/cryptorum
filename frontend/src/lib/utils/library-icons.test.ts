import tablerSprite from '../../../static/icons/tabler/outline.svg?raw';
import lucideSprite from '../../../static/icons/lucide/outline.svg?raw';
import phosphorSprite from '../../../static/icons/phosphor/regular.svg?raw';
import mingcuteSprite from '../../../static/icons/mingcute/line.svg?raw';
import remixSprite from '../../../static/icons/remix/line.svg?raw';
import iconoirSprite from '../../../static/icons/iconoir/outline.svg?raw';
import heroiconsSprite from '../../../static/icons/heroicons/outline.svg?raw';
import featherSprite from '../../../static/icons/feather/outline.svg?raw';
import gameIconsSprite from '../../../static/icons/game-icons/solid.svg?raw';
import { describe, expect, it } from 'vitest';
import {
	ALL_LIBRARY_ICONS,
	DEFAULT_AUDIO_LIBRARY_ICON,
	DEFAULT_LIBRARY_ICON,
	DEFAULT_MAGIC_SHELF_ICON,
	DEFAULT_SHELF_ICON,
	ICON_GRID_GAP,
	ICON_TILE_HEIGHT,
	SPRITE_ICON_PACKS,
	TABLER_LIBRARY_ICONS,
	calculateIconGridLayout,
	iconButtonLabel,
	parseLibraryIcon,
	sanitizeSvgMarkup,
	searchLibraryIcons,
	serializeCustomLibraryIcon,
	type SpriteIconSource
} from './library-icons';

const SPRITES_BY_PACK: Record<SpriteIconSource, string> = {
	tabler: tablerSprite,
	lucide: lucideSprite,
	phosphor: phosphorSprite,
	mingcute: mingcuteSprite,
	remix: remixSprite,
	iconoir: iconoirSprite,
	heroicons: heroiconsSprite,
	feather: featherSprite,
	'game-icons': gameIconsSprite
};

describe('Library icon packs', () => {
	it('matches every local sprite symbol 1:1 and preserves currentColor', () => {
		expect(SPRITE_ICON_PACKS.map((p) => p.id)).toEqual([
			'tabler',
			'lucide',
			'phosphor',
			'mingcute',
			'remix',
			'iconoir',
			'heroicons',
			'feather',
			'game-icons'
		]);

		for (const pack of SPRITE_ICON_PACKS) {
			const sprite = SPRITES_BY_PACK[pack.id];
			const symbols = new Set([...sprite.matchAll(/<symbol id="([^"]+)"/g)].map((m) => m[1]));

			expect(pack.icons.length).toBeGreaterThan(200);
			expect(symbols.size).toBe(pack.icons.length);
			for (const icon of pack.icons) {
				expect(symbols.has(icon.name)).toBe(true);
				expect(icon.svg).toContain(`${pack.spriteUrl}#${icon.name}`);
			}
			expect(sprite).toContain('currentColor');
			expect(sprite).not.toMatch(/<script|javascript:/i);
		}
		expect(TABLER_LIBRARY_ICONS.length).toBe(5233);
	});

	it('restores compact saved values across all packs including hyphenated IDs', () => {
		const tabler = parseLibraryIcon('tabler|books');
		expect(tabler?.source).toBe('tabler');
		expect(tabler?.label).toBe('Books');
		expect(tabler?.svg).toContain('<use href="/icons/tabler/outline.svg#books"');
		expect(iconButtonLabel('tabler|books')).toBe('Tabler: books');

		const lucide = parseLibraryIcon('lucide|swords');
		expect(lucide?.source).toBe('lucide');
		expect(lucide?.svg).toContain('<use href="/icons/lucide/outline.svg#swords"');
		expect(iconButtonLabel('lucide|swords')).toBe('Lucide: swords');

		const gameIcon = parseLibraryIcon('game-icons|dragon-head');
		expect(gameIcon?.source).toBe('game-icons');
		expect(gameIcon?.label).toBe('Dragon Head');
		expect(gameIcon?.svg).toContain('viewBox="0 0 512 512"');
		expect(gameIcon?.svg).toContain('<use href="/icons/game-icons/solid.svg#dragon-head"');
		expect(iconButtonLabel('game-icons|dragon-head')).toBe('Game Icons: dragon-head');

		const phosphor = parseLibraryIcon('phosphor|acorn');
		expect(phosphor?.source).toBe('phosphor');
		expect(phosphor?.svg).toContain('viewBox="0 0 256 256"');
		expect(iconButtonLabel('phosphor|acorn')).toBe('Phosphor: acorn');

		expect(parseLibraryIcon('tabler|unknown-or-removed')?.svg).toBe('');
		expect(parseLibraryIcon('game-icons|unknown-or-removed')?.svg).toBe('');
		expect(parseLibraryIcon('tabler|"><script>bad</script>')?.svg).toBe('');
	});

	it('ranks exact, prefix, substring, and typo matches across all packs', () => {
		const bookMatches = searchLibraryIcons(ALL_LIBRARY_ICONS, 'book');
		expect(bookMatches.length).toBeGreaterThan(20);
		expect(bookMatches[0].name).toBe('book');
		const firstEightSources = new Set(bookMatches.slice(0, 8).map((icon) => icon.source));
		expect(firstEightSources.size).toBeGreaterThan(3);

		// Multi-token search including pack name
		const gameDragon = searchLibraryIcons(ALL_LIBRARY_ICONS, 'dragon game');
		expect(gameDragon.length).toBeGreaterThan(0);
		expect(gameDragon.every((icon) => icon.source === 'game-icons')).toBe(true);

		// Typo fallback
		const typoHits = searchLibraryIcons(ALL_LIBRARY_ICONS, 'drgaon');
		expect(typoHits.some((icon) => icon.name.includes('dragon'))).toBe(true);
	});

	it('maps legacy Prime, SVG, and bare icons cleanly to Tabler/Lucide replacements and keeps custom icons working', () => {
		expect(DEFAULT_LIBRARY_ICON).toBe('tabler|book');
		expect(DEFAULT_AUDIO_LIBRARY_ICON).toBe('tabler|music');
		expect(DEFAULT_SHELF_ICON).toBe('tabler|bookmark');
		expect(DEFAULT_MAGIC_SHELF_ICON).toBe('tabler|sparkles');

		expect(parseLibraryIcon('book')?.value).toBe('tabler|book');
		expect(parseLibraryIcon('bookmark')?.value).toBe('tabler|bookmark');
		expect(parseLibraryIcon('sparkles')?.value).toBe('tabler|sparkles');
		expect(parseLibraryIcon('music')?.value).toBe('tabler|music');
		expect(parseLibraryIcon('fire')?.value).toBe('tabler|flame');
		expect(parseLibraryIcon('prime|book')?.value).toBe('tabler|book');
		expect(parseLibraryIcon('prime|library')?.value).toBe('lucide|library');
		expect(parseLibraryIcon('prime|cog')?.value).toBe('tabler|settings');
		expect(parseLibraryIcon('prime|sparkles')?.value).toBe('tabler|sparkles');
		expect(parseLibraryIcon('svg|rocket')?.value).toBe('lucide|rocket');
		expect(parseLibraryIcon('svg|chef-hat')?.value).toBe('lucide|chef-hat');
		expect(parseLibraryIcon('svg|skull')?.value).toBe('lucide|skull');

		for (const legacy of ['book', 'sparkles', 'prime|library', 'svg|rocket', 'svg|chef-hat']) {
			expect(parseLibraryIcon(legacy)?.svg).toContain('<use href="/icons/');
		}
		expect(ALL_LIBRARY_ICONS.every((icon) => icon.source !== ('prime' as string) && icon.source !== ('svg' as string))).toBe(true);

		const value = serializeCustomLibraryIcon('My icon', '<svg viewBox="0 0 24 24"></svg>');
		expect(parseLibraryIcon(value)?.name).toBe('My icon');
		expect(parseLibraryIcon(value)?.source).toBe('custom');
	});

	it('strips event handlers, unsafe tags, and javascript URIs from custom SVGs', () => {
		const malicious = '<svg viewBox="0 0 24 24" onload="alert(1)"><script>alert(2)</script><foreignObject><div>bad</div></foreignObject><a href="javascript:alert(3)"><path d="M0 0h24" onclick="alert(4)"/></a><use href="https://evil.example/x.svg#a"/><image href="data:image/svg+xml;base64,AAAA"/><animate attributeName="href" values="javascript:alert(5)"/></svg>';
		const sanitized = sanitizeSvgMarkup(malicious);
		expect(sanitized).toContain('<svg viewBox="0 0 24 24">');
		expect(sanitized).toContain('<path d="M0 0h24"/>');
		expect(sanitized).not.toMatch(/onload|onclick|script|foreignObject|javascript:|evil\.example|svg\+xml|animate/i);
		expect(sanitizeSvgMarkup('<img src="x" onerror="alert(1)"/>')).toBe('');
	});

	it('computes complete viewport-fitted grid pages with safe small-screen minimums', () => {
		// Desktop modal viewport (~1104x556): 10 cols x 5 rows = 50 complete icons, no overflow
		const desktop = calculateIconGridLayout(1104, 556);
		expect(desktop.cols).toBe(10);
		expect(desktop.rows).toBe(5);
		expect(desktop.pageSize).toBe(desktop.cols * desktop.rows);
		expect(desktop.rows * ICON_TILE_HEIGHT + (desktop.rows - 1) * ICON_GRID_GAP).toBeLessThanOrEqual(556);
		expect(desktop.needsScrollFallback).toBe(false);

		// Laptop viewport (~960x440): 9 cols x 4 rows = 36 complete icons
		const laptop = calculateIconGridLayout(960, 440);
		expect(laptop.cols).toBe(9);
		expect(laptop.rows).toBe(4);
		expect(laptop.pageSize).toBe(36);
		expect(laptop.needsScrollFallback).toBe(false);

		// Very short narrow viewport triggers scroll fallback while keeping safe minimums
		const shortViewport = calculateIconGridLayout(260, 150);
		expect(shortViewport.cols).toBe(2);
		expect(shortViewport.rows).toBe(2);
		expect(shortViewport.pageSize).toBe(4);
		expect(shortViewport.needsScrollFallback).toBe(true);
	});
});
