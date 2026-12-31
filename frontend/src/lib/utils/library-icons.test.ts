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
	SPRITE_ICON_PACKS,
	TABLER_LIBRARY_ICONS,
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

	it('keeps legacy and custom icons working', () => {
		expect(parseLibraryIcon('book')?.value).toBe('prime|book');
		expect(parseLibraryIcon('prime|book')?.svg).toContain('<svg');
		expect(parseLibraryIcon('svg|rocket')?.svg).toContain('<svg');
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
});
