import { describe, expect, it } from 'vitest';
import { getCoverThumbUrl, getLibraryCoverThumbSize } from './covers';

describe('getLibraryCoverThumbSize', () => {
	it('returns smaller thumbnails as grid density increases', () => {
		expect(getLibraryCoverThumbSize(8)).toBe('small');
		expect(getLibraryCoverThumbSize(7)).toBe('small');
		expect(getLibraryCoverThumbSize(6)).toBe('medium');
		expect(getLibraryCoverThumbSize(5)).toBe('medium');
		expect(getLibraryCoverThumbSize(4)).toBe('large');
		expect(getLibraryCoverThumbSize(2)).toBe('large');
	});
});

describe('getCoverThumbUrl', () => {
	it('includes size and optional cache-busting version', () => {
		expect(getCoverThumbUrl(42, 'medium')).toBe('/api/covers/42/thumb?size=medium');
		expect(getCoverThumbUrl(42, 'large', 1700000000)).toBe('/api/covers/42/thumb?size=large&v=1700000000');
	});
});
